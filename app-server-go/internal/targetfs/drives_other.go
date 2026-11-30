//go:build !windows

package targetfs

// LocalBrowseRoots returns the root filesystem path for unrestricted desktop
// folder browsing on POSIX hosts.
func LocalBrowseRoots() []string {
	return []string{"/"}
}
