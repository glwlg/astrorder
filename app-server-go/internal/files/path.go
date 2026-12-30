package files

import (
	"path/filepath"
	"strings"
)

// Preserve slash-based target paths; filepath.Dir on Windows rewrites Linux
// paths with backslashes before they reach the remote helper.
func fileParent(name string) string {
	if strings.HasPrefix(name, "/") {
		if index := strings.LastIndex(name, "/"); index > 0 {
			return name[:index]
		}
		return "/"
	}
	return filepath.Dir(name)
}

// normalizeRemotePOSIXPath repairs POSIX paths whose forward slashes were rewritten
// into backslashes by Windows filepath.Join (e.g. "\home\user\repo\a.mp4" -> "/home/user/repo/a.mp4").
func normalizeRemotePOSIXPath(p, connectionID string) string {
	if !strings.HasPrefix(p, `\`) || strings.HasPrefix(p, `\\`) {
		return p
	}
	cid := strings.TrimSpace(connectionID)
	if cid != "" && cid != "local" {
		return strings.ReplaceAll(p, `\`, "/")
	}
	// Even when connection_id is omitted (resolved later from session_id), single-leading-backslash
	// POSIX roots like \home\... are never valid Windows drive paths.
	rest := strings.ToLower(p[1:])
	if sep := strings.IndexByte(rest, '\\'); sep > 0 {
		switch rest[:sep] {
		case "home", "mnt", "tmp", "var", "opt", "srv", "root", "etc", "usr":
			return strings.ReplaceAll(p, `\`, "/")
		}
	}
	return p
}
