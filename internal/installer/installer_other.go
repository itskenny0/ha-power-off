//go:build !windows

package installer

import (
	"os"
	"path/filepath"
)

// On non-Windows hosts we point "install dir" at a temp path so unit tests
// can exercise the dispatch logic without permission issues. None of the
// bootstrap behaviour actually runs.

func installDir() string {
	return filepath.Join(os.TempDir(), "ha-power-installdir")
}

func installedExePath() string {
	return filepath.Join(installDir(), "ha-power")
}

func isInstalled() bool {
	_, err := os.Stat(installedExePath())
	return err == nil
}

func isRunningFromInstall() bool {
	self, err := os.Executable()
	if err != nil {
		return false
	}
	return self == installedExePath()
}

func bootstrap() (string, error) {
	// Non-Windows: pretend we did. Tests use this path; production
	// installs only run on Windows.
	return installedExePath(), nil
}

func createStartMenuShortcut() error { return nil }
