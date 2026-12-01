//go:build !windows

package main

func readOSClipboard(_ uintptr) (ClipboardPayload, error) {
	return ClipboardPayload{Kind: "empty"}, nil
}
