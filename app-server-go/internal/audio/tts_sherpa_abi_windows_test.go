//go:build windows

package audio

import (
	"testing"
	"unsafe"
)

func TestSherpaOnnxTTSCStructLayouts(t *testing.T) {
	checks := []struct {
		name string
		got  uintptr
		want uintptr
	}{
		{"VitsModelConfig.size", unsafe.Sizeof(cSherpaOfflineTtsVitsModelConfig{}), 56},
		{"MatchaModelConfig.size", unsafe.Sizeof(cSherpaOfflineTtsMatchaModelConfig{}), 56},
		{"KokoroModelConfig.size", unsafe.Sizeof(cSherpaOfflineTtsKokoroModelConfig{}), 64},
		{"KittenModelConfig.size", unsafe.Sizeof(cSherpaOfflineTtsKittenModelConfig{}), 48},
		{"ZipvoiceModelConfig.size", unsafe.Sizeof(cSherpaOfflineTtsZipvoiceModelConfig{}), 64},
		{"PocketModelConfig.size", unsafe.Sizeof(cSherpaOfflineTtsPocketModelConfig{}), 64},
		{"SupertonicModelConfig.size", unsafe.Sizeof(cSherpaOfflineTtsSupertonicModelConfig{}), 56},

		{"ModelConfig.size", unsafe.Sizeof(cSherpaOfflineTtsModelConfig{}), 424},
		{"ModelConfig.NumThreads", unsafe.Offsetof(cSherpaOfflineTtsModelConfig{}.NumThreads), 56},
		{"ModelConfig.Provider", unsafe.Offsetof(cSherpaOfflineTtsModelConfig{}.Provider), 64},
		{"ModelConfig.Matcha", unsafe.Offsetof(cSherpaOfflineTtsModelConfig{}.Matcha), 72},
		{"ModelConfig.Kokoro", unsafe.Offsetof(cSherpaOfflineTtsModelConfig{}.Kokoro), 128},
		{"ModelConfig.Kitten", unsafe.Offsetof(cSherpaOfflineTtsModelConfig{}.Kitten), 192},
		{"ModelConfig.Zipvoice", unsafe.Offsetof(cSherpaOfflineTtsModelConfig{}.Zipvoice), 240},
		{"ModelConfig.Pocket", unsafe.Offsetof(cSherpaOfflineTtsModelConfig{}.Pocket), 304},
		{"ModelConfig.Supertonic", unsafe.Offsetof(cSherpaOfflineTtsModelConfig{}.Supertonic), 368},

		{"TtsConfig.size", unsafe.Sizeof(cSherpaOfflineTtsConfig{}), 456},
		{"TtsConfig.RuleFsts", unsafe.Offsetof(cSherpaOfflineTtsConfig{}.RuleFsts), 424},
		{"TtsConfig.MaxNumSentences", unsafe.Offsetof(cSherpaOfflineTtsConfig{}.MaxNumSentences), 432},
		{"TtsConfig.RuleFars", unsafe.Offsetof(cSherpaOfflineTtsConfig{}.RuleFars), 440},
		{"TtsConfig.SilenceScale", unsafe.Offsetof(cSherpaOfflineTtsConfig{}.SilenceScale), 448},

		{"GeneratedAudio.size", unsafe.Sizeof(cSherpaGeneratedAudio{}), 16},
		{"GeneratedAudio.Samples", unsafe.Offsetof(cSherpaGeneratedAudio{}.Samples), 0},
		{"GeneratedAudio.N", unsafe.Offsetof(cSherpaGeneratedAudio{}.N), 8},
		{"GeneratedAudio.SampleRate", unsafe.Offsetof(cSherpaGeneratedAudio{}.SampleRate), 12},

		{"GenerationConfig.size", unsafe.Sizeof(cSherpaGenerationConfig{}), 104},
		{"GenerationConfig.SID", unsafe.Offsetof(cSherpaGenerationConfig{}.SID), 8},
		{"GenerationConfig.ReferenceAudio", unsafe.Offsetof(cSherpaGenerationConfig{}.ReferenceAudio), 16},
		{"GenerationConfig.ReferenceText", unsafe.Offsetof(cSherpaGenerationConfig{}.ReferenceText), 32},
		{"GenerationConfig.NumSteps", unsafe.Offsetof(cSherpaGenerationConfig{}.NumSteps), 40},
		{"GenerationConfig.Extra", unsafe.Offsetof(cSherpaGenerationConfig{}.Extra), 48},
		{"GenerationConfig.PhonemeCodepoints", unsafe.Offsetof(cSherpaGenerationConfig{}.PhonemeCodepoints), 56},
		{"GenerationConfig.Tokens", unsafe.Offsetof(cSherpaGenerationConfig{}.Tokens), 80},
		{"GenerationConfig.TokensNumSentences", unsafe.Offsetof(cSherpaGenerationConfig{}.TokensNumSentences), 96},
	}

	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %d, want %d (must match sherpa-onnx v2.0.3 c-api.h x64 ABI)", c.name, c.got, c.want)
		}
	}
}
