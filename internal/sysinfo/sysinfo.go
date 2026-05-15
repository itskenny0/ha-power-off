// Package sysinfo gathers the values published as HA sensors:
//
//	uptime          int64   seconds since boot
//	last_boot       time    absolute boot timestamp
//	user            string  active console-session user, "" when none
//	idle            int64   seconds since last input, -1 when unknown
//	cpu / mem / disk float64  0..100
//
// The Reader interface is platform-agnostic so the bridge can be exercised
// with a stub on Linux.
package sysinfo

import "time"

// Reading is a single snapshot. Negative values for IdleSeconds mean
// "unknown" (we can't determine the active session's idle time from a
// service running in session 0 without an impersonation dance — kept out
// of v1).
type Reading struct {
	UptimeSeconds int64     `json:"uptime_seconds"`
	LastBootTime  time.Time `json:"last_boot_time"`
	LoggedInUser  string    `json:"logged_in_user"`
	IdleSeconds   int64     `json:"idle_seconds"`
	CPUPercent    float64   `json:"cpu_percent"`
	MemoryPercent float64   `json:"memory_percent"`
	DiskPercent   float64   `json:"disk_percent"`
}

// Reader produces successive Readings. The CPU percent is computed against
// the previous Read() call, so the first call returns 0 there — pre-warm
// at startup if you care about the first sample.
type Reader interface {
	Read() Reading
}

// New returns the platform-native Reader.
func New() Reader { return newReader() }
