//go:build !windows

package power

import "fmt"

type stubDoer struct{}

func newDoer() Doer { return stubDoer{} }

// Do logs the action on non-Windows so dev builds + bridge tests can
// drive the bridge end-to-end without flipping the host's power state.
func (stubDoer) Do(a Action) error {
	switch a {
	case ActionShutdown, ActionReboot, ActionSuspend, ActionHibernate,
		ActionLock, ActionDisplayOff:
		return nil
	}
	return fmt.Errorf("power: unsupported action %q on non-Windows host", a)
}
