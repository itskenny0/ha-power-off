//go:build windows

package installer

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"ha-power/internal/logx"
)

const (
	appDirName = "HA Power"
	exeName    = "ha-power.exe"
)

func installDir() string {
	pf := os.Getenv("ProgramFiles")
	if pf == "" {
		pf = `C:\Program Files`
	}
	return filepath.Join(pf, appDirName)
}

func installedExePath() string {
	return filepath.Join(installDir(), exeName)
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
	self = strings.ToLower(self)
	installed := strings.ToLower(installedExePath())
	return self == installed
}

// bootstrap is the install-or-update routine. It:
//
//  1. Stops the HA Power service if it's running.
//  2. Terminates any running ha-power.exe processes other than ourselves.
//  3. Copies the running binary to %ProgramFiles%\HA Power\ha-power.exe.
//
// It does NOT restart anything — main.go decides whether to start the
// service back up or launch the tray.
func bootstrap() (string, error) {
	if isRunningFromInstall() {
		return installedExePath(), ErrAlreadyInstalled
	}

	if err := os.MkdirAll(installDir(), 0o755); err != nil {
		return "", fmt.Errorf("mkdir %s: %w", installDir(), err)
	}

	stopServiceBestEffort()
	killOtherInstances()

	src, err := os.Executable()
	if err != nil {
		return "", err
	}
	dst := installedExePath()

	// Retry copy a few times — the OS may take a moment to release the
	// previous .exe's file handle after taskkill /F.
	var copyErr error
	for i := 0; i < 10; i++ {
		copyErr = copyFile(src, dst)
		if copyErr == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if copyErr != nil {
		return "", fmt.Errorf("copy to %s: %w", dst, copyErr)
	}
	logx.Infof("installer: copied %s → %s", src, dst)
	return dst, nil
}

// copyFile copies src → dst, replacing dst if it exists.
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	// Move the old binary aside first so we never lose it mid-copy. We'll
	// delete the .old file lazily on next install or when the OS reboots.
	if _, statErr := os.Stat(dst); statErr == nil {
		old := dst + ".old"
		_ = os.Remove(old)
		if err := os.Rename(dst, old); err != nil {
			// As a last resort try deleting outright — Rename can fail
			// across an Antivirus hook even if Remove succeeds.
			if rmErr := os.Remove(dst); rmErr != nil {
				return fmt.Errorf("rename old: %w / remove old: %v", err, rmErr)
			}
		}
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return nil
}

// stopServiceBestEffort tells SCM to stop HAPower. Failures (service not
// installed, already stopped) are silently ignored.
func stopServiceBestEffort() {
	cmd := exec.Command("sc.exe", "stop", "HAPower")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	_ = cmd.Run()
	// Give SCM a beat to actually unload the binary.
	time.Sleep(500 * time.Millisecond)
}

// killOtherInstances forcibly terminates any ha-power.exe processes that
// aren't us. Used during an in-place update to free the file handle on the
// installed binary.
func killOtherInstances() {
	self := os.Getpid()
	cmd := exec.Command(
		"taskkill.exe", "/F", "/IM", exeName,
		"/FI", fmt.Sprintf("PID ne %d", self),
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	_ = cmd.Run()
}

// createStartMenuShortcut writes "HA Power Settings.lnk" into the
// All-Users Start menu via WScript.Shell. We shell out to PowerShell
// rather than pulling in a COM library — the script is six lines and
// PowerShell ships with every Windows we target.
func createStartMenuShortcut() error {
	pd := os.Getenv("ProgramData")
	if pd == "" {
		return fmt.Errorf("ProgramData unset")
	}
	dir := filepath.Join(pd, "Microsoft", "Windows", "Start Menu", "Programs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	lnk := filepath.Join(dir, "HA Power Settings.lnk")
	exe := installedExePath()

	// Single-quote everything inside the PS command so embedded backslashes
	// (Windows paths) survive. PowerShell single-quoted strings allow
	// embedded single quotes by doubling them; none of our paths contain
	// quotes, so we don't worry about that.
	script := fmt.Sprintf(
		`$ws=New-Object -ComObject WScript.Shell;`+
			`$s=$ws.CreateShortcut('%s');`+
			`$s.TargetPath='%s';`+
			`$s.Arguments='--open-settings';`+
			`$s.IconLocation='%s,0';`+
			`$s.Description='Open HA Power settings in your browser';`+
			`$s.Save()`,
		lnk, exe, exe,
	)
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("powershell shortcut: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	logx.Infof("installer: start menu shortcut → %s", lnk)
	return nil
}
