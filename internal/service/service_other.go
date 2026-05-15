//go:build !windows

package service

import "errors"

var errNotWindows = errors.New("service: Windows-only")

func inRunningService() (bool, error)                                  { return false, nil }
func run(start func(stop <-chan struct{}) error) error                 { return errNotWindows }
func install(exePath string) error                                     { return errNotWindows }
func uninstall() error                                                 { return nil }
func isInstalled() (bool, error)                                       { return false, nil }
func isRunning() (bool, error)                                         { return false, nil }
func startSvc() error                                                  { return errNotWindows }
func stopSvc() error                                                   { return nil }
