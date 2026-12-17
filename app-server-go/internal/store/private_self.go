package store

import (
	"fmt"
	"strings"
)

// PrivateNoosphereSelfKind marks internal native Agent sessions owned exclusively
// by the Noosphere digital twin chamber. These sessions stay hidden from public
// session catalogs, search, notifications, and live EventHub broadcasts.
const PrivateNoosphereSelfKind = "noosphere_self"

const privateSelfDirSegment = "/noosphere-self"

// IsPrivateNoosphereSelfWorkspace reports whether ws is or lies inside a managed
// noosphere-self private chamber directory (local or POSIX WSL/SSH).
func IsPrivateNoosphereSelfWorkspace(ws string) bool {
	norm := strings.ToLower(strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(ws), "\\", "/"), "/"))
	if norm == "" {
		return false
	}
	return strings.HasSuffix(norm, privateSelfDirSegment) || strings.Contains(norm, privateSelfDirSegment+"/")
}

// IsPrivateNoosphereSelfSession reports whether a session catalog row belongs
// to the private Noosphere chamber and must never be exposed on public exits.
func IsPrivateNoosphereSelfSession(row map[string]any) bool {
	if row == nil {
		return false
	}
	if nk, ok := row["native_kind"].(string); ok && strings.EqualFold(strings.TrimSpace(nk), PrivateNoosphereSelfKind) {
		return true
	}
	if ws, ok := row["workspace"].(string); ok && IsPrivateNoosphereSelfWorkspace(ws) {
		return true
	}
	if row["native_kind"] != nil && strings.EqualFold(strings.TrimSpace(fmt.Sprint(row["native_kind"])), PrivateNoosphereSelfKind) {
		return true
	}
	return false
}
