//go:build windows

package power

import (
	"fmt"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

type winDoer struct{}

func newDoer() Doer { return winDoer{} }

var (
	powrprof          = windows.NewLazySystemDLL("powrprof.dll")
	procSetSuspend    = powrprof.NewProc("SetSuspendState")
	user32            = windows.NewLazySystemDLL("user32.dll")
	procLockWS        = user32.NewProc("LockWorkStation")
	procPostMessageW  = user32.NewProc("PostMessageW")
	procFindWindowW   = user32.NewProc("FindWindowW")
)

const (
	// HWND_BROADCAST sends to every top-level window.
	hwndBroadcast = uintptr(0xFFFF)
	// WM_SYSCOMMAND with SC_MONITORPOWER and lParam=2 means "monitor off".
	wmSysCommand    = 0x0112
	scMonitorPower  = 0xF170
	monitorPowerOff = 2
)

func (winDoer) Do(a Action) error {
	switch a {
	case ActionShutdown:
		return runShutdown("/s")
	case ActionReboot:
		return runShutdown("/r")
	case ActionSuspend:
		return setSuspend(false)
	case ActionHibernate:
		return setSuspend(true)
	case ActionLock:
		return lockWorkstation()
	case ActionDisplayOff:
		return displayOff()
	}
	return ErrUnknownAction
}

// runShutdown shells out to shutdown.exe so we don't have to manage
// SE_SHUTDOWN_NAME privileges by hand. /t 0 means "now"; /f forces apps to
// close (otherwise a hung app can veto the shutdown). We hide the console
// window via SysProcAttr.
func runShutdown(mode string) error {
	cmd := exec.Command("shutdown.exe", mode, "/t", "0", "/f")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("shutdown %s: %w", mode, err)
	}
	// Don't Wait — shutdown initiates immediately, no point blocking.
	return nil
}

// setSuspend triggers S3 (sleep) or S4 (hibernate). The wakeup-events flag
// is FALSE because we want normal wake sources. The disable-wakeup-events
// flag is FALSE too. (See SetSuspendState docs — both BOOLs are normally
// FALSE for "behave like the power button".)
//
// SetSuspendState only works if hibernation is enabled on the system when
// called with hibernate=TRUE. We return the underlying syscall error so the
// HA button press at least gets a meaningful log line if it fails.
func setSuspend(hibernate bool) error {
	hb := uintptr(0)
	if hibernate {
		hb = 1
	}
	ret, _, err := procSetSuspend.Call(hb, 0, 0)
	if ret == 0 {
		return fmt.Errorf("SetSuspendState: %w", err)
	}
	return nil
}

func lockWorkstation() error {
	ret, _, err := procLockWS.Call()
	if ret == 0 {
		return fmt.Errorf("LockWorkStation: %w", err)
	}
	return nil
}

// displayOff posts WM_SYSCOMMAND/SC_MONITORPOWER to HWND_BROADCAST. The
// message travels via the standard window-message route, so it only reaches
// windows visible to the calling session. From the tray (user session) this
// works fine; from a service running in session 0 it's a no-op — Windows
// session 0 isolation doesn't forward window messages to the user desktop.
// A future version could spawn a helper in the active session via
// CreateProcessAsUser. For now we just document the limitation.
func displayOff() error {
	// FindWindowW(nil, nil) is invalid; we use HWND_BROADCAST directly.
	ret, _, err := procPostMessageW.Call(
		hwndBroadcast,
		uintptr(wmSysCommand),
		uintptr(scMonitorPower),
		uintptr(monitorPowerOff),
	)
	if ret == 0 {
		return fmt.Errorf("PostMessage SC_MONITORPOWER: %w", err)
	}
	return nil
}

// touch keeps procFindWindowW and unsafe.Pointer "used" so we don't lose
// them when reaching for them later (e.g. an in-session message target).
// `go vet` complains about unused imports otherwise — we keep the pointer
// imported because future revisions will need it for CreateProcessAsUser.
var _ = unsafe.Sizeof(uintptr(0))
var _ = procFindWindowW
