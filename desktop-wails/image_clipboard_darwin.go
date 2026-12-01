//go:build darwin

package main

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"strings"
	"time"
)

func copyImageToClipboard(img image.Image, _ uintptr) (bool, error) {
	tmp, err := os.CreateTemp("", "astrorder-clip-*.png")
	if err != nil {
		return false, err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := png.Encode(tmp, img); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}

	const script = `on run argv
	set p to item 1 of argv
	set the clipboard to (read (POSIX file p) as «class PNGf»)
end run`
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", script, tmpPath).CombinedOutput()
	if err != nil {
		return false, fmt.Errorf("cannot write macOS image clipboard: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return true, nil
}
