package connections

import "time"

// SetAgyQuotaQueryPausedForTest overrides agyQuotaQueryPaused for a single test
// and returns a restore callback.
func SetAgyQuotaQueryPausedForTest(paused bool) func() {
	prev := agyQuotaQueryPaused
	agyQuotaQueryPaused = paused
	return func() {
		agyQuotaQueryPaused = prev
	}
}

// SetAgySwitchBusyRetryForTest overrides the transient runtime-busy retry window
// for AGY account switches and returns a restore callback.
func SetAgySwitchBusyRetryForTest(interval, timeout time.Duration) func() {
	prevInterval := agySwitchBusyRetryInterval
	prevTimeout := agySwitchBusyRetryTimeout
	agySwitchBusyRetryInterval = interval
	agySwitchBusyRetryTimeout = timeout
	return func() {
		agySwitchBusyRetryInterval = prevInterval
		agySwitchBusyRetryTimeout = prevTimeout
	}
}
