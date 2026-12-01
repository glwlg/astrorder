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

// Info describes the running binary build and target platform.
type Info struct {
	Version    string `json:"version"`
	Commit     string `json:"commit"`
	BuildDate  string `json:"build_date"`
	UpdateRepo string `json:"update_repo"`
	Platform   string `json:"platform"`
	Arch       string `json:"arch"`
}

// Current returns the build metadata for the current process.
func Current() Info {
	return Info{
		Version:    Version,
		Commit:     Commit,
		BuildDate:  BuildDate,
		UpdateRepo: UpdateRepo,
		Platform:   runtime.GOOS,
		Arch:       runtime.GOARCH,
	}
}

// Summary returns a single-line version identifier for CLI --version flags.
func Summary(binary string) string {
	return fmt.Sprintf("%s %s (%s/%s, commit=%s, built=%s)", binary, Version, runtime.GOOS, runtime.GOARCH, Commit, BuildDate)
}
