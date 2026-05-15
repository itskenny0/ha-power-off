//go:build windows

package startup

import (
	"errors"
	"strings"

	"golang.org/x/sys/windows/registry"

	"ha-power/internal/installer"
)

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

// SetEnabled writes (or deletes) our Run-key entry. The value is the
// quoted path to the INSTALLED binary — using the installer's canonical
// path means a fresh bootstrap can flip the toggle before exiting and the
// user's next login will pick up the installed copy.
func SetEnabled(enable bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !enable {
		if err := k.DeleteValue(appName); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	exe := installer.InstalledExePath()
	return k.SetStringValue(appName, `"`+exe+`"`)
}

// IsEnabled reports whether our Run-key entry points at the installed
// binary. Returns (false, nil) if the value is missing.
func IsEnabled() (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	defer k.Close()
	v, _, err := k.GetStringValue(appName)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	return strings.EqualFold(strings.Trim(v, `"`), installer.InstalledExePath()), nil
}
