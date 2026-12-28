//go:build windows

package perf

import (
	"syscall"
	"unsafe"
)

var (
	psapiDLL                  = syscall.NewLazyDLL("psapi.dll")
	procGetProcessMemoryInfo  = psapiDLL.NewProc("GetProcessMemoryInfo")
	kernel32DLL               = syscall.NewLazyDLL("kernel32.dll")
	procK32GetProcessMemInfo  = kernel32DLL.NewProc("K32GetProcessMemoryInfo")
)

type processMemoryCountersEx struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
	PrivateUsage               uintptr
}

// readProcessMemoryMB queries the current process WorkingSet and Private Commit
// sizes in MB via psapi.dll GetProcessMemoryInfo (falling back to kernel32.dll).
func readProcessMemoryMB() (workingSetMB, privateMB float64) {
	proc := procGetProcessMemoryInfo
	if err := proc.Find(); err != nil {
		proc = procK32GetProcessMemInfo
		if err := proc.Find(); err != nil {
			return 0, 0
		}
	}
	handle, err := syscall.GetCurrentProcess()
	if err != nil {
		return 0, 0
	}
	var pmc processMemoryCountersEx
	pmc.CB = uint32(unsafe.Sizeof(pmc))
	r1, _, _ := proc.Call(
		uintptr(handle),
		uintptr(unsafe.Pointer(&pmc)),
		uintptr(pmc.CB),
	)
	if r1 == 0 {
		return 0, 0
	}
	const mb = 1024.0 * 1024.0
	workingSetMB = float64(pmc.WorkingSetSize) / mb
	priv := pmc.PrivateUsage
	if priv == 0 {
		priv = pmc.PagefileUsage
	}
	privateMB = float64(priv) / mb
	return workingSetMB, privateMB
}
