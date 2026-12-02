//go:build darwin

package toolchain

import "astrorder.dev/app-server/internal/envtarget"

func readSystemRegistryPaths() []string {
	return envtarget.DarwinSystemAndShellPaths()
}
