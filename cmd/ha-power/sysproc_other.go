//go:build !windows

package main

import "syscall"

// hiddenSysProcAttr is a no-op on non-Windows; we only spawn helpers on
// Windows for service install/uninstall and tray re-launch.
func hiddenSysProcAttr() *syscall.SysProcAttr { return nil }
