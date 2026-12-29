//go:build !windows && !js

package bridge

import "os"

// detectOSLanguages reads POSIX locale environment variables on Unix systems
// (macOS GUI launches without LANG are additionally synced from NSLocale /
// AppleLanguages via mygo.App.PreferredLanguages inside SyncWebViewLocaleFromApp).
func detectOSLanguages() []string {
	return parseEnvLocaleList(os.Getenv)
}
