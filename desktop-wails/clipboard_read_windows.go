//go:build windows

package main

import (
	"errors"
	"syscall"
	"unsafe"
)

const (
	cfDIB         = 8
	cfUnicodeText = 13
	cfDIBV5       = 17
)

var (
	clipReadOpen       = clipboardUser32.NewProc("OpenClipboard")
	clipReadClose      = clipboardUser32.NewProc("CloseClipboard")
	clipReadIsAvail    = clipboardUser32.NewProc("IsClipboardFormatAvailable")
	clipReadGetData    = clipboardUser32.NewProc("GetClipboardData")
	clipReadGlobalLock = clipboardKernel32.NewProc("GlobalLock")
	clipReadGlobalFree = clipboardKernel32.NewProc("GlobalUnlock")
	clipReadGlobalSize = clipboardKernel32.NewProc("GlobalSize")
	clipReadMoveMemory = clipboardKernel32.NewProc("RtlMoveMemory")
)

func readOSClipboard(owner uintptr) (ClipboardPayload, error) {
	ok, _, err := clipReadOpen.Call(owner)
	if ok == 0 {
		return ClipboardPayload{}, errors.New("无法打开系统剪贴板: " + err.Error())
	}
	defer clipReadClose.Call()

	// Prefer image if the user copied a generated image from ChatGPT / Gemini / Grok.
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

	// Otherwise read Unicode text (Markdown reply / highlighted selection).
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
