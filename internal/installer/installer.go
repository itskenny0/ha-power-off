// Package installer copies the running binary into Program Files on first
// launch, and replaces it on subsequent launches (the "bootstrapper"
// behaviour). This is what makes a single .exe both the installer and the
// installed app: running it from anywhere outside the install dir means
// "install or update me there."
//
// The install dir is %ProgramFiles%\HA Power\ on Windows. Stub paths are
// used on non-Windows hosts so the package still compiles for tests.
package installer

import "errors"

// ErrAlreadyInstalled is returned when Bootstrap is called from a binary
// that's already at the install path.
var ErrAlreadyInstalled = errors.New("installer: already running from install dir")

// InstallDir returns the directory the app installs itself into.
func InstallDir() string { return installDir() }

// InstalledExePath returns the canonical path of the installed binary.
func InstalledExePath() string { return installedExePath() }

// IsInstalled reports whether InstalledExePath() exists on disk.
func IsInstalled() bool { return isInstalled() }

// IsRunningFromInstall reports whether the current binary is the installed
// copy. Used by main() to decide between "bootstrap" and "run" modes.
func IsRunningFromInstall() bool { return isRunningFromInstall() }

// Bootstrap copies the running binary into the install dir, stopping any
// running tray instance and any running service first, then optionally
// restarts whichever was active. Returns the installed exe path.
func Bootstrap() (string, error) { return bootstrap() }

// CreateStartMenuShortcut drops an "HA Power Settings.lnk" into the
// All-Users Start menu pointing at the installed binary with the
// --open-settings flag, so the user can re-launch the settings page at
// any time. No-op on non-Windows.
func CreateStartMenuShortcut() error { return createStartMenuShortcut() }
