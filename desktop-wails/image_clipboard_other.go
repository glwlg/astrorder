//go:build !windows && !darwin

package main

import (
	"errors"
	"image"
)

func copyImageToClipboard(_ image.Image, _ uintptr) (bool, error) {
	return false, errors.New("image clipboard is only supported on Windows and macOS")
}
