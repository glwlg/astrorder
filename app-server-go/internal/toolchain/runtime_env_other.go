//go:build !windows && !darwin

package toolchain

func readSystemRegistryPaths() []string {
	return nil
}
