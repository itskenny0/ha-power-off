// ha-power — Home Assistant ↔ Windows power-state bridge.
//
// One binary, three modes:
//
//   - bootstrap: run from anywhere outside the install dir. Copies self to
//     %ProgramFiles%\HA Power\, drops a Start-menu shortcut, and hands off
//     to the installed copy. Idempotent — re-running upgrades.
//   - tray:     run from the install dir as a normal (admin-elevated)
//     user process. Shows a tray icon, hosts the settings server, drives
//     the bridge.
//   - service:  launched by SCM with --service. No tray; same settings
//     server + bridge, running as LocalSystem.
//
// Dispatch is decided in main() by looking at args, svc.IsWindowsService,
// and the install-dir check. Everything below the dispatch is shared.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"ha-power/internal/bridge"
	"ha-power/internal/config"
	"ha-power/internal/haclient"
	"ha-power/internal/installer"
	"ha-power/internal/logx"
	"ha-power/internal/power"
	"ha-power/internal/service"
	"ha-power/internal/settings"
	"ha-power/internal/startup"
	"ha-power/internal/sysinfo"
	"ha-power/internal/tray"
)

func main() {
	var (
		flagService      = flag.Bool("service", false, "run as a Windows service (used by SCM)")
		flagOpenSet      = flag.Bool("open-settings", false, "open the running instance's settings URL in a browser and exit")
		flagInstallSvc   = flag.Bool("install-service", false, "register and start the Windows service, then exit")
		flagUninstallSvc = flag.Bool("uninstall-service", false, "stop and unregister the Windows service, then exit")
	)
	flag.Parse()

	// --open-settings: read port.txt + open browser, exit. If no running
	// instance is found, fall through to start tray mode (so the Start menu
	// shortcut Just Works whether or not the app is already up).
	if *flagOpenSet {
		if u := readPortFile(); u != "" {
			_ = haclient.OpenBrowser(u)
			return
		}
		*flagOpenSet = false // fall through
	}

	if *flagInstallSvc {
		exitWithErr(runInstallService())
		return
	}
	if *flagUninstallSvc {
		exitWithErr(runUninstallService())
		return
	}

	// SCM-launched service.
	if isSvc, err := service.InRunningService(); err == nil && isSvc {
		runService()
		return
	}
	if *flagService {
		runService()
		return
	}

	// Outside install dir → bootstrap (install or update in place).
	if !installer.IsRunningFromInstall() && runtime.GOOS == "windows" {
		runBootstrap()
		return
	}

	runTray()
}

// ---- bootstrap -------------------------------------------------------------

func runBootstrap() {
	cfgDir, _ := config.Dir()
	_ = logx.Init(cfgDir)
	logx.Infof("ha-power: bootstrap (pid=%d, exe=%q)", os.Getpid(), selfExe())

	serviceWasRunning, _ := service.IsRunning()
	serviceWasInstalled, _ := service.IsInstalled()

	installedPath, err := installer.Bootstrap()
	if err != nil && !errors.Is(err, installer.ErrAlreadyInstalled) {
		fmt.Fprintf(os.Stderr, "install failed: %v\n", err)
		os.Exit(1)
	}

	if err := installer.CreateStartMenuShortcut(); err != nil {
		logx.Warnf("start menu shortcut: %v", err)
	}

	cfg, _ := config.Load()

	switch {
	case serviceWasInstalled:
		// Update path: service exists. Restart it so SCM reloads the
		// (now-replaced) binary. The user keeps their service mode.
		if serviceWasRunning {
			if err := service.Start(); err != nil {
				logx.Warnf("service start after update: %v", err)
			}
		}
	case cfg.ServiceMode:
		// Config says "service" but no service is installed (clean
		// install on a fresh machine where the user had previously
		// chosen service mode). Honour it.
		if err := service.Install(installedPath); err != nil {
			logx.Warnf("service install: %v", err)
		} else {
			_ = service.Start()
		}
	default:
		// Default: launch the installed tray copy.
		cmd := exec.Command(installedPath)
		cmd.SysProcAttr = hiddenSysProcAttr()
		if err := cmd.Start(); err != nil {
			logx.Warnf("launch installed tray: %v", err)
		}
	}

	// Open the settings page so the user knows where to go next.
	time.Sleep(700 * time.Millisecond)
	if u := readPortFile(); u != "" {
		_ = haclient.OpenBrowser(u)
	}
}

// ---- service mode ----------------------------------------------------------

func runService() {
	cfgDir, _ := config.Dir()
	_ = logx.Init(cfgDir)
	logx.Infof("ha-power: service (pid=%d)", os.Getpid())

	err := service.Run(func(stop <-chan struct{}) error {
		cfg, _ := config.Load()
		app := newApp(cfg, settings.ModeService)

		ss, err := settings.Start(app)
		if err != nil {
			return err
		}
		app.settings = ss
		defer ss.Stop()

		ctx, cancel := context.WithCancel(context.Background())
		app.cancelRoot = cancel
		defer cancel()

		go app.bridgeLoop(ctx)

		<-stop
		cancel()
		// Give bridge a beat to unwind.
		waitWithTimeout(&app.wg, 3*time.Second)
		return nil
	})
	if err != nil {
		logx.Errorf("service.Run: %v", err)
	}
}

// ---- tray mode -------------------------------------------------------------

func runTray() {
	cfgDir, _ := config.Dir()
	_ = logx.Init(cfgDir)
	logx.Infof("ha-power: tray (pid=%d)", os.Getpid())

	cfg, err := config.Load()
	if err != nil {
		logx.Errorf("load config: %v", err)
		cfg = &config.Config{}
		cfg.Defaults()
	}

	app := newApp(cfg, settings.ModeTray)

	ss, err := settings.Start(app)
	if err != nil {
		logx.Errorf("settings server: %v", err)
		os.Exit(1)
	}
	app.settings = ss
	defer ss.Stop()

	t := tray.New(app)
	app.tray = t

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app.cancelRoot = cancel
	go app.bridgeLoop(ctx)
	go app.tickerLoop(ctx)
	go signalLoop(ctx, cancel)

	// First-launch: open settings if no HA URL is set.
	if cfg.HomeAssistantURL == "" || cfg.RefreshToken == "" {
		go func() {
			time.Sleep(800 * time.Millisecond)
			_ = haclient.OpenBrowser(ss.URL())
		}()
	}

	t.Run() // blocks until tray quits
	cancel()
	waitWithTimeout(&app.wg, 3*time.Second)
}

// ---- --install-service / --uninstall-service one-shots --------------------

func runInstallService() error {
	cfgDir, _ := config.Dir()
	_ = logx.Init(cfgDir)
	logx.Infof("ha-power: --install-service")
	if err := service.Install(installer.InstalledExePath()); err != nil {
		return err
	}
	if err := service.Start(); err != nil {
		return err
	}
	cfg, _ := config.Load()
	cfg.ServiceMode = true
	cfg.RunAtStartup = false
	_ = config.Save(cfg)
	_ = startup.SetEnabled(false)
	return nil
}

func runUninstallService() error {
	cfgDir, _ := config.Dir()
	_ = logx.Init(cfgDir)
	logx.Infof("ha-power: --uninstall-service")
	if err := service.Stop(); err != nil {
		logx.Warnf("service stop: %v", err)
	}
	if err := service.Uninstall(); err != nil {
		return err
	}
	cfg, _ := config.Load()
	cfg.ServiceMode = false
	_ = config.Save(cfg)
	return nil
}

// ---- App: the shared coordinator ------------------------------------------

// App is the central controller used by tray + settings. Both modes share
// it; the only field that differs is whether `tray` is non-nil.
type App struct {
	cfg   *config.Config
	cfgMu sync.Mutex
	mode  settings.Mode

	doer   power.Doer
	reader sysinfo.Reader

	tray     *tray.Tray
	settings *settings.Server

	wg sync.WaitGroup

	kickReconnect chan struct{}
	cancelRoot    context.CancelFunc

	connected atomic.Bool
	statusMsg atomic.Value // string

	authMu sync.Mutex
	authCh chan settings.AuthStatus
}

func newApp(cfg *config.Config, mode settings.Mode) *App {
	a := &App{
		cfg:    cfg,
		mode:   mode,
		doer:   power.New(),
		reader: sysinfo.New(),
	}
	a.statusMsg.Store("Starting…")
	return a
}

func (a *App) setStatus(s string) { a.statusMsg.Store(s) }
func (a *App) getStatus() string {
	if v, ok := a.statusMsg.Load().(string); ok {
		return v
	}
	return ""
}

// ---- Controller implementations -------------------------------------------

// tray.Controller

func (a *App) Status() tray.Status {
	a.cfgMu.Lock()
	url := a.cfg.HomeAssistantURL
	a.cfgMu.Unlock()
	return tray.Status{
		Connected:  a.connected.Load(),
		StatusText: a.getStatus(),
		HassURL:    url,
	}
}

func (a *App) OpenSettings() { _ = haclient.OpenBrowser(a.settings.URL()) }
func (a *App) OpenHomeAssistant() {
	a.cfgMu.Lock()
	u := a.cfg.HomeAssistantURL
	a.cfgMu.Unlock()
	if u != "" {
		_ = haclient.OpenBrowser(u)
	}
}
func (a *App) Reconnect() { a.kickReconnectOnce() }
func (a *App) Quit() {
	if a.cancelRoot != nil {
		a.cancelRoot()
	}
	if a.tray != nil {
		a.tray.Quit()
	}
}

// settings.Controller

func (a *App) GetConfig() *config.Config {
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	c := *a.cfg
	return &c
}

func (a *App) SaveConfig(c *config.Config) error {
	a.cfgMu.Lock()
	if c.HostSlug != "" {
		a.cfg.HostSlug = c.HostSlug
	}
	if c.SensorIntervalSec > 0 {
		a.cfg.SensorIntervalSec = c.SensorIntervalSec
	}
	err := config.Save(a.cfg)
	a.cfgMu.Unlock()
	a.kickReconnectOnce()
	return err
}

func (a *App) Disconnect() error {
	a.cfgMu.Lock()
	a.cfg.HomeAssistantURL = ""
	a.cfg.RefreshToken = ""
	a.cfg.ClientID = ""
	err := config.Save(a.cfg)
	a.cfgMu.Unlock()
	a.kickReconnectOnce()
	return err
}

func (a *App) GetStatus() settings.Status {
	return settings.Status{
		Connected: a.connected.Load(),
		Mode:      a.mode,
		Message:   a.getStatus(),
	}
}

func (a *App) GetMode() settings.Mode { return a.mode }

func (a *App) SetRunAtStartup(enable bool) error {
	if err := startup.SetEnabled(enable); err != nil {
		return err
	}
	a.cfgMu.Lock()
	a.cfg.RunAtStartup = enable
	err := config.Save(a.cfg)
	a.cfgMu.Unlock()
	return err
}

func (a *App) IsRunAtStartup() bool {
	on, err := startup.IsEnabled()
	if err != nil {
		return false
	}
	return on
}

func (a *App) OpenHomeAssistantOK() bool {
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	return a.cfg.HomeAssistantURL != ""
}

// SetServiceMode delegates the actual SCM work to a child process so we
// don't deadlock when (un)installing the service we're currently hosting.
// The child runs ha-power.exe --install-service / --uninstall-service and
// flips cfg.ServiceMode itself. Our process then exits a moment later so
// the new runtime can take over.
func (a *App) SetServiceMode(enable bool) error {
	exe := installer.InstalledExePath()
	if exe == "" {
		return fmt.Errorf("install path not known")
	}
	flag := "--install-service"
	if !enable {
		flag = "--uninstall-service"
	}
	cmd := exec.Command(exe, flag)
	cmd.SysProcAttr = hiddenSysProcAttr()
	if err := cmd.Start(); err != nil {
		return err
	}
	// Drop our local cfg cache so the next status read reflects intent
	// (even before the child completes).
	a.cfgMu.Lock()
	a.cfg.ServiceMode = enable
	a.cfgMu.Unlock()

	// Give the HTTP handler a beat to send its response, then exit so the
	// child can take over the install/uninstall cleanly.
	go func() {
		time.Sleep(1500 * time.Millisecond)
		if a.cancelRoot != nil {
			a.cancelRoot()
		}
		if a.tray != nil {
			a.tray.Quit()
		}
	}()
	return nil
}

func (a *App) StartAuthorize(hassURL string) (chan settings.AuthStatus, error) {
	a.authMu.Lock()
	if a.authCh != nil {
		a.authMu.Unlock()
		return nil, fmt.Errorf("authorization already in progress")
	}
	ch := make(chan settings.AuthStatus, 16)
	a.authCh = ch
	a.authMu.Unlock()

	go func() {
		defer func() {
			a.authMu.Lock()
			a.authCh = nil
			a.authMu.Unlock()
			close(ch)
		}()
		emit := func(stage, text string) {
			select {
			case ch <- settings.AuthStatus{Stage: stage, Text: text}:
			default:
			}
		}
		a.setStatus("Authorising with " + hassURL + "…")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		opts := haclient.AuthorizeOptions{
			HassURL:  hassURL,
			OnStatus: func(s string) { emit("info", s) },
			// Always push the URL to the page rather than opening in our
			// own process — in service mode our process is in session 0
			// and openBrowser wouldn't be visible to the user. The page's
			// JS handles the window.open in both modes.
			OnAuthURL: func(u string) { emit("auth_url", u) },
		}
		tok, err := haclient.Authorize(ctx, opts)
		if err != nil {
			a.setStatus("Error: " + err.Error())
			emit("error", err.Error())
			return
		}
		a.cfgMu.Lock()
		a.cfg.HomeAssistantURL = hassURL
		a.cfg.RefreshToken = tok.RefreshToken
		a.cfg.ClientID = tok.ClientID
		_ = config.Save(a.cfg)
		a.cfgMu.Unlock()
		emit("success", "Connected. Setting up entities…")
		a.kickReconnectOnce()
	}()
	return ch, nil
}

// ---- bridge loop -----------------------------------------------------------

func (a *App) kickReconnectOnce() {
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	if a.kickReconnect != nil {
		select {
		case a.kickReconnect <- struct{}{}:
		default:
		}
	}
}

func (a *App) bridgeLoop(ctx context.Context) {
	a.wg.Add(1)
	defer a.wg.Done()
	a.cfgMu.Lock()
	a.kickReconnect = make(chan struct{}, 1)
	kick := a.kickReconnect
	a.cfgMu.Unlock()

	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		cfg := a.snapshotCfg()
		if cfg.HomeAssistantURL == "" || cfg.RefreshToken == "" {
			a.connected.Store(false)
			a.setStatus("Not connected — open Settings to authorise")
			a.refreshTray()
			select {
			case <-ctx.Done():
				return
			case <-kick:
				continue
			}
		}

		a.setStatus("Refreshing access token…")
		a.refreshTray()
		tok, err := haclient.Refresh(ctx, cfg.HomeAssistantURL, cfg.ClientID, cfg.RefreshToken)
		if err != nil {
			a.connected.Store(false)
			a.setStatus("Token refresh failed: " + err.Error())
			a.refreshTray()
			logx.Errorf("token refresh: %v", err)
			if waitOrKick(ctx, kick, backoff) {
				return
			}
			backoff = nextBackoff(backoff)
			continue
		}

		a.setStatus("Connecting…")
		a.refreshTray()
		runCtx, runCancel := context.WithCancel(ctx)
		bridgeDone := make(chan error, 1)
		go func() {
			bridgeDone <- bridge.Run(runCtx, cfg, tok.AccessToken, a.doer, a.reader)
		}()

		time.AfterFunc(2*time.Second, func() {
			if runCtx.Err() == nil {
				a.connected.Store(true)
				a.setStatus("Connected to " + cfg.HomeAssistantURL)
				a.refreshTray()
			}
		})

		select {
		case <-ctx.Done():
			runCancel()
			<-bridgeDone
			return
		case <-kick:
			runCancel()
			<-bridgeDone
			backoff = time.Second
			continue
		case err := <-bridgeDone:
			runCancel()
			a.connected.Store(false)
			if err != nil {
				a.setStatus("Disconnected: " + err.Error())
				logx.Warnf("bridge: %v", err)
			} else {
				a.setStatus("Disconnected")
			}
			a.refreshTray()
			if waitOrKick(ctx, kick, backoff) {
				return
			}
			backoff = nextBackoff(backoff)
		}
	}
}

// tickerLoop keeps the tray status fresh.
func (a *App) tickerLoop(ctx context.Context) {
	a.wg.Add(1)
	defer a.wg.Done()
	t := time.NewTicker(750 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.refreshTray()
		}
	}
}

func (a *App) snapshotCfg() *config.Config {
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	c := *a.cfg
	return &c
}

func (a *App) refreshTray() {
	if a.tray != nil {
		a.tray.Refresh()
	}
}

// ---- helpers ---------------------------------------------------------------

func waitOrKick(ctx context.Context, kick chan struct{}, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return true
	case <-kick:
		return false
	case <-t.C:
		return false
	}
}

func nextBackoff(d time.Duration) time.Duration {
	d *= 2
	if d > 60*time.Second {
		return 60 * time.Second
	}
	return d
}

func signalLoop(ctx context.Context, cancel context.CancelFunc) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	select {
	case <-ctx.Done():
	case <-ch:
		logx.Infof("signal received, exiting")
		cancel()
	}
}

func waitWithTimeout(wg *sync.WaitGroup, d time.Duration) {
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(d):
	}
}

func readPortFile() string {
	dir, err := config.Dir()
	if err != nil {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(dir, "port.txt"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func selfExe() string {
	e, _ := os.Executable()
	return e
}

func exitWithErr(err error) {
	if err == nil {
		return
	}
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
