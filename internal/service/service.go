// Package service is the Windows-service wrapper around the bridge.
//
// The same binary is both the service host (when launched by SCM with the
// --service flag) and a tool that can install/uninstall/start/stop the
// service from a normal admin-elevated invocation. The settings page calls
// Install/Uninstall when the user toggles "Run as Windows service."
package service

// Name and DisplayName are the SCM-visible identifiers.
const (
	Name        = "HAPower"
	DisplayName = "HA Power"
	Description = "Exposes Windows power state (shutdown/reboot/suspend/...) and system sensors to Home Assistant."
)

// InRunningService reports whether the current process was launched by SCM
// as a Windows service (vs. via console). Used by main() to choose
// service-mode vs. tray-mode dispatch.
func InRunningService() (bool, error) { return inRunningService() }

// Run blocks until SCM (or the user) tells the service to stop. start() is
// called exactly once; it should run until <-stop fires and then return.
//
// On non-Windows this is a stub — the package compiles for tests only.
func Run(start func(stop <-chan struct{}) error) error { return run(start) }

// Install registers the service with SCM, pointed at exePath with the
// "--service" argument so it knows to dispatch as a service on launch.
// Start type is Automatic.
func Install(exePath string) error { return install(exePath) }

// Uninstall removes the service from SCM. Best-effort; missing services
// return nil.
func Uninstall() error { return uninstall() }

// IsInstalled reports whether the service is registered with SCM.
func IsInstalled() (bool, error) { return isInstalled() }

// IsRunning reports whether the service is in the RUNNING state.
func IsRunning() (bool, error) { return isRunning() }

// Start asks SCM to start the service. Returns once the request is
// accepted; doesn't wait for RUNNING state.
func Start() error { return startSvc() }

// Stop asks SCM to stop the service and waits up to a few seconds for
// STOPPED. Failures (service not installed, already stopped) return nil.
func Stop() error { return stopSvc() }
