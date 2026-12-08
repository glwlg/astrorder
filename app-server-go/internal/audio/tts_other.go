//go:build !windows && !darwin

package audio

import "context"

func isSystemTTSSupported() bool {
	return false
}

func synthesizeSystemTTS(_ context.Context, _ string, _ string, _ float64) ([]byte, error) {
	return nil, errTTSUnsupported
}
