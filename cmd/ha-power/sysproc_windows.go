//go:build windows

package main

import "syscall"

// hiddenSysProcAttr is the SysProcAttr we hand to exec.Cmd whenever we
// spawn an internal helper (the install/uninstall child, the launched
// tray after bootstrap) so the GUI binary doesn't flash a console window.
// CREATE_NO_WINDOW = 0x08000000.
func hiddenSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}
