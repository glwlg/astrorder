//go:build windows

package wechatheal

import (
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ResetShareSender terminates stale WeChat WinWeixinShare shareSender.exe
// helper processes so WeChat spawns a fresh instance that recreates
// %TEMP%\WeixinShare\Placeholders and reconnects its Cloud Files sync root.
func ResetShareSender() Result {
	res := Result{Attempted: true}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		res.Detail = fmt.Sprintf("CreateToolhelp32Snapshot failed: %v", err)
		return res
	}
	defer windows.CloseHandle(snap)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		res.Detail = fmt.Sprintf("Process32First failed: %v", err)
		return res
	}

	var errs []string
	for {
		exeName := windows.UTF16ToString(entry.ExeFile[:])
		if strings.EqualFold(exeName, "shareSender.exe") {
			handle, openErr := windows.OpenProcess(
				windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE,
				false,
				entry.ProcessID,
			)
			if openErr != nil {
				errs = append(errs, fmt.Sprintf("pid=%d open: %v", entry.ProcessID, openErr))
			} else {
				var pathBuf [windows.MAX_LONG_PATH]uint16
				bufLen := uint32(len(pathBuf))
				fullPath := ""
				if qErr := windows.QueryFullProcessImageName(handle, 0, &pathBuf[0], &bufLen); qErr == nil && bufLen > 0 {
					fullPath = windows.UTF16ToString(pathBuf[:bufLen])
				}
				if IsShareSenderImagePath(exeName, fullPath) {
					if termErr := windows.TerminateProcess(handle, 0); termErr != nil {
						errs = append(errs, fmt.Sprintf("pid=%d terminate: %v", entry.ProcessID, termErr))
					} else {
						res.KilledPIDs = append(res.KilledPIDs, entry.ProcessID)
					}
				}
				_ = windows.CloseHandle(handle)
			}
		}
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}

	switch {
	case len(res.KilledPIDs) > 0:
		res.Detail = fmt.Sprintf("terminated %d stale WeChat shareSender.exe process(es)", len(res.KilledPIDs))
	case len(errs) > 0:
		res.Detail = strings.Join(errs, "; ")
	default:
		res.Detail = "no running WeChat shareSender.exe process found"
	}
	return res
}
