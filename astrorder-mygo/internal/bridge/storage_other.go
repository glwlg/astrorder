//go:build !(js && wasm)

package bridge

// LocalStorageGet is a no-op stub on non-WASM targets.
func LocalStorageGet(_ string) (string, bool, error) {
	return "", false, nil
}

// LocalStorageSet is a no-op stub on non-WASM targets.
func LocalStorageSet(_, _ string) error {
	return nil
}

// LocalStorageRemove is a no-op stub on non-WASM targets.
func LocalStorageRemove(_ string) error {
	return nil
}
