// Package tray owns the systray icon and menu in tray mode. The package
// is not used in service mode — services in session 0 cannot show a tray
// icon under Windows session isolation.
//
// The Controller interface keeps the tray decoupled from the rest of the
// app so tests can swap in a fake.
package tray

import (
	"image/color"
	"sync"

	"fyne.io/systray"

	"ha-power/internal/logx"
)

// Controller is what the tray needs from main(): status, menu callbacks.
type Controller interface {
	Status() Status
	OpenSettings()
	OpenHomeAssistant()
	Reconnect()
	Quit()
}

// Status is a snapshot of what the tray should render.
type Status struct {
	Connected  bool
	StatusText string
	HassURL    string
}

// Tray is the live tray instance. One per process.
type Tray struct {
	c Controller

	mu      sync.Mutex
	mHeader *systray.MenuItem
	mURL    *systray.MenuItem
}

// New creates a tray bound to c. Call Run to start (blocking) and Quit to
// stop. systray's main loop wraps everything.
func New(c Controller) *Tray { return &Tray{c: c} }

func (t *Tray) Run() {
	systray.Run(t.onReady, t.onExit)
}

func (t *Tray) Quit() { systray.Quit() }

// Refresh re-reads status from the controller and updates menu titles +
// the icon. Safe to call from any goroutine after onReady has run.
func (t *Tray) Refresh() {
	st := t.c.Status()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.mHeader != nil {
		t.mHeader.SetTitle(emptyDefault(st.StatusText, "HA Power"))
	}
	if t.mURL != nil {
		if st.HassURL == "" {
			t.mURL.SetTitle("Open Home Assistant (not configured)")
			t.mURL.Disable()
		} else {
			t.mURL.SetTitle("Open Home Assistant")
			t.mURL.Enable()
		}
	}
	systray.SetTooltip("HA Power — " + emptyDefault(st.StatusText, "starting"))
	systray.SetIcon(buildIcon(iconColor(st.Connected), !st.Connected))
}

func (t *Tray) onReady() {
	st := t.c.Status()
	systray.SetIcon(buildIcon(iconColor(st.Connected), !st.Connected))
	systray.SetTitle("")
	systray.SetTooltip("HA Power")

	t.mu.Lock()
	t.mHeader = systray.AddMenuItem(emptyDefault(st.StatusText, "HA Power"), "Current status")
	t.mHeader.Disable()
	systray.AddSeparator()

	mSettings := systray.AddMenuItem("Settings…", "Open the settings page in your browser")
	t.mURL = systray.AddMenuItem("Open Home Assistant", "Open the configured HA instance")
	mReconnect := systray.AddMenuItem("Reconnect", "Drop and re-establish the HA connection")
	systray.AddSeparator()
	mQuit := systray.AddMenuItem("Quit", "Exit HA Power")
	t.mu.Unlock()

	t.Refresh()

	go func() {
		for {
			select {
			case <-mSettings.ClickedCh:
				t.c.OpenSettings()
			case <-t.mURL.ClickedCh:
				t.c.OpenHomeAssistant()
			case <-mReconnect.ClickedCh:
				t.c.Reconnect()
			case <-mQuit.ClickedCh:
				logx.Infof("tray: quit selected")
				t.c.Quit()
				return
			}
		}
	}()
}

func (t *Tray) onExit() {
	logx.Infof("tray: systray exiting")
}

func iconColor(connected bool) color.RGBA {
	if connected {
		// HA blue.
		return color.RGBA{R: 0x03, G: 0xa9, B: 0xf4, A: 0xff}
	}
	return color.RGBA{R: 0x9e, G: 0x9e, B: 0x9e, A: 0xff}
}

func emptyDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
