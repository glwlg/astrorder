//go:build js && wasm

package state

func loadMessageCachePlatform() (map[string]CachedSessionMessages, bool, error) {
	return nil, false, nil
}

func saveMessageCachePlatform(_ map[string]CachedSessionMessages) error {
	return nil
}
