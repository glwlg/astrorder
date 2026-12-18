//go:build !windows

package wechatheal

// ResetShareSender is a no-op on non-Windows hosts.
func ResetShareSender() Result {
	return Result{
		Attempted: false,
		Detail:    "WeChat shareSender self-heal is only supported on Windows",
	}
}
