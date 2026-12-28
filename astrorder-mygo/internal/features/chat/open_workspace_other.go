//go:build !windows

package chat

import "fmt"

func detectDefaultWSLDistro() string {
	return ""
}

func openPathWithPlatformFallback(path string) error {
	return fmt.Errorf("platform explorer fallback unavailable for %s", path)
}
