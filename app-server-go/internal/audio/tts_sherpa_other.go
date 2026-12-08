//go:build !windows

package audio

import "errors"

func isLocalTTSSupported() bool {
	return false
}

func loadNativeTTSEngine(_, _ string) (LocalTTSEngine, error) {
	return nil, errors.New("本地离线 Sherpa-ONNX 语音合成原生动态库当前仅在 Windows x64 启用；macOS/Linux 可使用云端神经语音接口或系统原生语音")
}
