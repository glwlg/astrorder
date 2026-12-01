package buildinfo

import (
	"fmt"
	"runtime"
)

// Build metadata injected at link time via -ldflags -X.
var (
	Version    = "0.1.0-dev"
	Commit     = "unknown"
	BuildDate  = "unknown"
	UpdateRepo = "glwlg/astrorder"
)

// Summary returns a single-line version identifier for CLI --version flags.
func Summary(binary string) string {
	return fmt.Sprintf("%s %s (%s/%s, commit=%s, built=%s)", binary, Version, runtime.GOOS, runtime.GOARCH, Commit, BuildDate)
}
