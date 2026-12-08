//go:build !windows

package audio

import "errors"

func loadNativeVoiceprintEngine(runtimeDir, vadModelPath, speakerModelPath string) (VoiceprintEngine, error) {
	return nil, errors.New("native sherpa-onnx voiceprint DLL loader is currently enabled on Windows; adaptive VAD fallback is active")
}
