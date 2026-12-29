//go:build windows

package main

import (
	"bytes"
	"errors"
	"sync"
	"syscall"
	"unsafe"
)

const (
	cfDIB         = 8
	cfUnicodeText = 13
	cfHDROP       = 15
	cfDIBV5       = 17
)

var (
	clipShell32           = syscall.NewLazyDLL("shell32.dll")
	clipReadOpen          = clipboardUser32.NewProc("OpenClipboard")
	clipReadClose         = clipboardUser32.NewProc("CloseClipboard")
	clipReadIsAvail       = clipboardUser32.NewProc("IsClipboardFormatAvailable")
	clipReadGetData       = clipboardUser32.NewProc("GetClipboardData")
	clipRegisterFormatW   = clipboardUser32.NewProc("RegisterClipboardFormatW")
	clipDragQueryFileW    = clipShell32.NewProc("DragQueryFileW")
	clipReadGlobalLock    = clipboardKernel32.NewProc("GlobalLock")
	clipReadGlobalFree    = clipboardKernel32.NewProc("GlobalUnlock")
	clipReadGlobalSize    = clipboardKernel32.NewProc("GlobalSize")
	clipReadMoveMemory    = clipboardKernel32.NewProc("RtlMoveMemory")
	clipPNGFormatOnce     sync.Once
	clipPNGFormatID       uintptr
)

func getClipboardPNGFormatID() uintptr {
	clipPNGFormatOnce.Do(func() {
		name, err := syscall.UTF16PtrFromString("PNG")
		if err != nil {
			return
		}
		id, _, _ := clipRegisterFormatW.Call(uintptr(unsafe.Pointer(name)))
		clipPNGFormatID = id
	})
	return clipPNGFormatID
}

// hasOSClipboardImageOrFiles performs a fast lock-free format availability probe
// to check whether the Windows clipboard currently holds an image or file drop.
func hasOSClipboardImageOrFiles() bool {
	if pngFmt := getClipboardPNGFormatID(); pngFmt != 0 {
		if avail, _, _ := clipReadIsAvail.Call(pngFmt); avail != 0 {
			return true
		}
	}
	for _, fmtID := range []uintptr{cfDIB, cfDIBV5, cfHDROP} {
		if avail, _, _ := clipReadIsAvail.Call(fmtID); avail != 0 {
			return true
		}
	}
	return false
}

func readOSClipboard(owner uintptr) (ClipboardPayload, error) {
	ok, _, err := clipReadOpen.Call(owner)
	if ok == 0 {
		return ClipboardPayload{}, errors.New("无法打开系统剪贴板: " + err.Error())
	}
	defer clipReadClose.Call()

	// 1. Prefer native lossless PNG format (Windows 11 Snipping Tool, WeChat, PixPin, browsers).
	if pngFmt := getClipboardPNGFormatID(); pngFmt != 0 {
		if avail, _, _ := clipReadIsAvail.Call(pngFmt); avail != 0 {
			if hMem, _, _ := clipReadGetData.Call(pngFmt); hMem != 0 {
				if size, _, _ := clipReadGlobalSize.Call(hMem); size >= 8 && size <= maxClipboardImageBytes {
					if ptr, _, _ := clipReadGlobalLock.Call(hMem); ptr != 0 {
						raw := make([]byte, size)
						clipReadMoveMemory.Call(uintptr(unsafe.Pointer(&raw[0])), ptr, size)
						clipReadGlobalFree.Call(hMem)
						if bytes.HasPrefix(raw, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
							return imageClipboardPayload(raw), nil
						}
					}
				}
			}
		}
	}

	// 2. Fallback to CF_DIB / CF_DIBV5 bitmap screenshots.
	for _, fmtID := range []uintptr{cfDIB, cfDIBV5} {
		avail, _, _ := clipReadIsAvail.Call(fmtID)
		if avail == 0 {
			continue
		}
		hMem, _, _ := clipReadGetData.Call(fmtID)
		if hMem == 0 {
			continue
		}
		size, _, _ := clipReadGlobalSize.Call(hMem)
		if size < 40 || size > maxClipboardImageBytes {
			continue
		}
		ptr, _, _ := clipReadGlobalLock.Call(hMem)
		if ptr == 0 {
			continue
		}
		raw := make([]byte, size)
		clipReadMoveMemory.Call(uintptr(unsafe.Pointer(&raw[0])), ptr, size)
		clipReadGlobalFree.Call(hMem)

		if pngBytes, decErr := decodeDIBToPNG(raw); decErr == nil && len(pngBytes) > 0 {
			return imageClipboardPayload(pngBytes), nil
		}
	}

	// 3. Support files copied in Windows Explorer (CF_HDROP).
	if availDrop, _, _ := clipReadIsAvail.Call(cfHDROP); availDrop != 0 {
		if hDrop, _, _ := clipReadGetData.Call(cfHDROP); hDrop != 0 {
			count, _, _ := clipDragQueryFileW.Call(hDrop, 0xFFFFFFFF, 0, 0)
			if count > 0 && count <= 32 {
				files := make([]string, 0, count)
				for i := uintptr(0); i < count; i++ {
					need, _, _ := clipDragQueryFileW.Call(hDrop, i, 0, 0)
					if need == 0 || need > 32768 {
						continue
					}
					buf := make([]uint16, need+1)
					got, _, _ := clipDragQueryFileW.Call(hDrop, i, uintptr(unsafe.Pointer(&buf[0])), need+1)
					if got > 0 {
						if p := syscall.UTF16ToString(buf); p != "" {
							files = append(files, p)
						}
					}
				}
				if len(files) > 0 {
					return ClipboardPayload{Kind: "files", Files: files}, nil
				}
			}
		}
	}

	// 4. Otherwise read Unicode text (Markdown reply / highlighted selection).
	availText, _, _ := clipReadIsAvail.Call(cfUnicodeText)
	if availText != 0 {
		hMem, _, _ := clipReadGetData.Call(cfUnicodeText)
		if hMem != 0 {
			size, _, _ := clipReadGlobalSize.Call(hMem)
			if size >= 2 && size <= 16*1024*1024 {
				ptr, _, _ := clipReadGlobalLock.Call(hMem)
				if ptr != 0 {
					u16Len := size / 2
					u16 := make([]uint16, u16Len)
					clipReadMoveMemory.Call(uintptr(unsafe.Pointer(&u16[0])), ptr, u16Len*2)
					clipReadGlobalFree.Call(hMem)
					text := syscall.UTF16ToString(u16)
					if text != "" {
						return ClipboardPayload{Kind: "text", Text: text}, nil
					}
				}
			}
		}
	}

	return ClipboardPayload{Kind: "empty"}, nil
}
