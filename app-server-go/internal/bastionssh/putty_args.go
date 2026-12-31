package bastionssh

import "astrorder.dev/app-server/internal/bastionssh/puttybridge"

// PuttySavedSession holds fields resolved from a saved PuTTY session (Windows Registry).
type PuttySavedSession = puttybridge.PuttySavedSession

// PuttySessionLoader resolves a PuTTY -load <name> session; nil defaults to Windows Registry lookup.
type PuttySessionLoader = puttybridge.PuttySessionLoader

// ParsePuttyArgs parses command-line arguments passed by an enterprise bastion SSO launcher
// to putty.exe (excluding argv[0]). It supports standard PuTTY flags, ssh:// URIs, -pwfile,
// -i key paths, and -load saved sessions, while producing a redacted SanitizedArgs slice.
func ParsePuttyArgs(args []string, loadSession PuttySessionLoader) (DialConfig, error) {
	return puttybridge.ParsePuttyArgs(args, loadSession)
}
