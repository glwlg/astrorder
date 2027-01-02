//go:build !(js && wasm)

package api

import "context"

const useAppLevelKeepalive = false

func startBrowserWakeSignal(_ context.Context) (<-chan struct{}, func()) {
	return nil, func() {}
}
