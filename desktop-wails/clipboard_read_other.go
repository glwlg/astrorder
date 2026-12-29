//go:build !windows

package main

func hasOSClipboardImageOrFiles() bool {
	return false
}

func readOSClipboard(_ uintptr) (ClipboardPayload, error) {
	return ClipboardPayload{Kind: "empty"}, nil
}
