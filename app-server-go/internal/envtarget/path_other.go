//go:build !darwin

package envtarget

// DarwinSystemAndShellPaths is a no-op on non-macOS platforms.
func DarwinSystemAndShellPaths() []string {
	return nil
}
