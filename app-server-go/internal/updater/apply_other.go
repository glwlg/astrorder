//go:build !windows && !darwin

package updater

import (
	"context"
	"runtime"
)

// ApplyPackage is only supported on Windows and macOS desktop installations.
func ApplyPackage(_ context.Context, opts ApplyOptions) (ApplyResult, error) {
	return ApplyResult{
		OK:       false,
		Version:  opts.Version,
		Platform: runtime.GOOS,
		Arch:     runtime.GOARCH,
	}, ErrUnavailable
}
