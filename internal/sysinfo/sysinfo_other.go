//go:build !windows

package sysinfo

import (
	"os"
	"time"
)

type stubReader struct {
	start time.Time
}

func newReader() Reader {
	return &stubReader{start: time.Now()}
}

// Read returns deterministic values for cross-platform builds + tests.
// Uptime/boot reflect when the process started so the test fixtures get
// non-zero numbers.
func (s *stubReader) Read() Reading {
	uname := os.Getenv("USER")
	if uname == "" {
		uname = os.Getenv("USERNAME")
	}
	return Reading{
		UptimeSeconds: int64(time.Since(s.start).Seconds()),
		LastBootTime:  s.start,
		LoggedInUser:  uname,
		IdleSeconds:   0,
		CPUPercent:    0,
		MemoryPercent: 0,
		DiskPercent:   0,
	}
}
