//go:build windows

package sysinfo

import (
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type winReader struct {
	mu sync.Mutex

	// CPU state for delta computation.
	haveLast                                 bool
	lastIdle, lastKernel, lastUser           uint64
}

func newReader() Reader { return &winReader{} }

var (
	kernel32           = windows.NewLazySystemDLL("kernel32.dll")
	user32             = windows.NewLazySystemDLL("user32.dll")
	wtsapi32           = windows.NewLazySystemDLL("wtsapi32.dll")

	procGetTickCount64           = kernel32.NewProc("GetTickCount64")
	procGlobalMemoryStatusEx     = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetDiskFreeSpaceExW      = kernel32.NewProc("GetDiskFreeSpaceExW")
	procGetSystemTimes           = kernel32.NewProc("GetSystemTimes")
	procGetLastInputInfo         = user32.NewProc("GetLastInputInfo")
	procWTSGetActiveSessionId    = kernel32.NewProc("WTSGetActiveConsoleSessionId")
	procWTSQuerySessionInfoW     = wtsapi32.NewProc("WTSQuerySessionInformationW")
	procWTSFreeMemory            = wtsapi32.NewProc("WTSFreeMemory")
)

// memoryStatusEx mirrors MEMORYSTATUSEX from <sysinfoapi.h>.
type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

// lastInputInfo mirrors LASTINPUTINFO.
type lastInputInfo struct {
	Size    uint32
	Time    uint32
}

func (r *winReader) Read() Reading {
	r.mu.Lock()
	defer r.mu.Unlock()

	now := time.Now()
	tick := getTickCount64()
	uptimeSec := int64(tick / 1000)
	bootTime := now.Add(-time.Duration(tick) * time.Millisecond)

	return Reading{
		UptimeSeconds: uptimeSec,
		LastBootTime:  bootTime,
		LoggedInUser:  activeSessionUser(),
		IdleSeconds:   idleSeconds(tick),
		CPUPercent:    r.cpuPercent(),
		MemoryPercent: memoryPercent(),
		DiskPercent:   diskPercent(`C:\`),
	}
}

func getTickCount64() uint64 {
	ret, _, _ := procGetTickCount64.Call()
	return uint64(ret)
}

// idleSeconds returns seconds since last user input. We compare GetTickCount64
// against LASTINPUTINFO.Time (DWORD, milliseconds since boot wrapping every
// ~49 days). When this code runs in a service (session 0), the LASTINPUTINFO
// time is the session-0 idle, which is almost always equal to uptime —
// reject implausibly-large values to avoid publishing nonsense.
func idleSeconds(tickMs uint64) int64 {
	var lii lastInputInfo
	lii.Size = uint32(unsafe.Sizeof(lii))
	ret, _, _ := procGetLastInputInfo.Call(uintptr(unsafe.Pointer(&lii)))
	if ret == 0 {
		return -1
	}
	// LASTINPUTINFO.Time is GetTickCount() (32-bit, ms). On a fresh boot
	// the value is 0 → idle == tick. We can't tell that apart from a real
	// "user has been idle since boot" without more state. If the computed
	// idle is within 2s of uptime, assume we're in a non-input session and
	// publish "unknown".
	tick32 := uint32(tickMs & 0xFFFFFFFF)
	if tick32 < lii.Time {
		// Wraparound; treat as unknown.
		return -1
	}
	idleMs := int64(tick32 - lii.Time)
	if int64(tickMs)-idleMs < 2000 {
		return -1
	}
	return idleMs / 1000
}

func memoryPercent() float64 {
	var s memoryStatusEx
	s.Length = uint32(unsafe.Sizeof(s))
	ret, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&s)))
	if ret == 0 {
		return 0
	}
	return float64(s.MemoryLoad)
}

func diskPercent(path string) float64 {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0
	}
	var freeAvail, total, freeTotal uint64
	ret, _, _ := procGetDiskFreeSpaceExW.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&freeAvail)),
		uintptr(unsafe.Pointer(&total)),
		uintptr(unsafe.Pointer(&freeTotal)),
	)
	if ret == 0 || total == 0 {
		return 0
	}
	used := total - freeTotal
	return float64(used) / float64(total) * 100
}

// cpuPercent uses GetSystemTimes. On Windows the "kernel" total INCLUDES
// idle, so the formula is 1 - (deltaIdle / (deltaKernel + deltaUser)).
// First call seeds the baseline and returns 0.
func (r *winReader) cpuPercent() float64 {
	var idleFT, kernelFT, userFT windows.Filetime
	ret, _, _ := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idleFT)),
		uintptr(unsafe.Pointer(&kernelFT)),
		uintptr(unsafe.Pointer(&userFT)),
	)
	if ret == 0 {
		return 0
	}
	idle := ft64(idleFT)
	kernel := ft64(kernelFT)
	user := ft64(userFT)

	if !r.haveLast {
		r.lastIdle, r.lastKernel, r.lastUser = idle, kernel, user
		r.haveLast = true
		return 0
	}
	dIdle := idle - r.lastIdle
	dKernel := kernel - r.lastKernel
	dUser := user - r.lastUser
	r.lastIdle, r.lastKernel, r.lastUser = idle, kernel, user

	total := dKernel + dUser
	if total == 0 {
		return 0
	}
	busy := total - dIdle
	pct := float64(busy) / float64(total) * 100
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return pct
}

func ft64(f windows.Filetime) uint64 {
	return (uint64(f.HighDateTime) << 32) | uint64(f.LowDateTime)
}

// activeSessionUser returns the username of the active console session.
// Empty string when no user is logged in (e.g. at the lock/login screen
// with no cached profile).
func activeSessionUser() string {
	idRet, _, _ := procWTSGetActiveSessionId.Call()
	sessID := uint32(idRet)
	if sessID == 0xFFFFFFFF {
		return ""
	}
	const wtsUserName = 5 // WTS_INFO_CLASS.WTSUserName
	const wtsCurrentServer = 0
	var buf *uint16
	var bytes uint32
	ret, _, _ := procWTSQuerySessionInfoW.Call(
		uintptr(wtsCurrentServer),
		uintptr(sessID),
		uintptr(wtsUserName),
		uintptr(unsafe.Pointer(&buf)),
		uintptr(unsafe.Pointer(&bytes)),
	)
	if ret == 0 || buf == nil {
		return ""
	}
	name := windows.UTF16PtrToString(buf)
	procWTSFreeMemory.Call(uintptr(unsafe.Pointer(buf)))
	return name
}
