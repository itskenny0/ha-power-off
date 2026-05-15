// Package power exposes the Windows power-state actions that the HA buttons
// trigger: shutdown, reboot, suspend, hibernate, lock, and turn-off-displays.
//
// All actions are blocking-from-the-OS's-perspective but return immediately
// from this code: shutdown.exe forks and exits, SetSuspendState returns once
// the suspend transition begins, PostMessage queues a message and returns.
// The bridge therefore acks the HA button press synchronously and lets the
// machine do whatever it does next.
package power

import "fmt"

// Action is a string-typed enum of supported power operations. The string
// form is also the suffix in the HA entity_id (input_button.windows_<action>_<slug>),
// which is why these values are stable and short.
type Action string

const (
	ActionShutdown   Action = "shutdown"
	ActionReboot     Action = "reboot"
	ActionSuspend    Action = "suspend"
	ActionHibernate  Action = "hibernate"
	ActionLock       Action = "lock"
	ActionDisplayOff Action = "display_off"
)

// AllActions returns every supported action in stable display order.
func AllActions() []Action {
	return []Action{
		ActionShutdown,
		ActionReboot,
		ActionSuspend,
		ActionHibernate,
		ActionLock,
		ActionDisplayOff,
	}
}

// Label returns a human-readable name for the action — used as the HA
// helper's `name` field and the settings-page label.
func (a Action) Label() string {
	switch a {
	case ActionShutdown:
		return "Shut down"
	case ActionReboot:
		return "Reboot"
	case ActionSuspend:
		return "Suspend"
	case ActionHibernate:
		return "Hibernate"
	case ActionLock:
		return "Lock"
	case ActionDisplayOff:
		return "Turn off displays"
	}
	return string(a)
}

// Icon returns the Material Design Icon slug HA should show on the button.
func (a Action) Icon() string {
	switch a {
	case ActionShutdown:
		return "mdi:power"
	case ActionReboot:
		return "mdi:restart"
	case ActionSuspend:
		return "mdi:power-sleep"
	case ActionHibernate:
		return "mdi:snowflake"
	case ActionLock:
		return "mdi:lock"
	case ActionDisplayOff:
		return "mdi:monitor-off"
	}
	return "mdi:flash"
}

// Doer is the runtime power surface. Real implementation lives in
// power_windows.go; the *_other.go file provides a stub for cross-compile.
type Doer interface {
	Do(a Action) error
}

// New returns the platform-native Doer.
func New() Doer { return newDoer() }

// ErrUnknownAction is returned for actions outside the AllActions() set.
var ErrUnknownAction = fmt.Errorf("power: unknown action")
