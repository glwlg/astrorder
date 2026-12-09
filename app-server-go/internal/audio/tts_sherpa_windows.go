//go:build windows

package audio

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Exact C ABI struct definitions matching sherpa-onnx v2.0.3 sherpa-onnx/c-api/c-api.h (x64).

type cSherpaOfflineTtsVitsModelConfig struct {
	Model       *byte
	Lexicon     *byte
	Tokens      *byte
	DataDir     *byte
	NoiseScale  float32
	NoiseScaleW float32
	LengthScale float32
	_pad0       int32
	DictDir     *byte
}

type cSherpaOfflineTtsMatchaModelConfig struct {
	AcousticModel *byte
	Vocoder       *byte
	Lexicon       *byte
	Tokens        *byte
	DataDir       *byte
	NoiseScale    float32
	LengthScale   float32
	DictDir       *byte
}

type cSherpaOfflineTtsKokoroModelConfig struct {
	Model       *byte
	Voices      *byte
	Tokens      *byte
	DataDir     *byte
	LengthScale float32
	_pad0       int32
	DictDir     *byte
	Lexicon     *byte
	Lang        *byte
}

type cSherpaOfflineTtsKittenModelConfig struct {
	Model       *byte
	Voices      *byte
	Tokens      *byte
	DataDir     *byte
	LengthScale float32
	_pad0       int32
	Lexicon     *byte
}

type cSherpaOfflineTtsZipvoiceModelConfig struct {
	Tokens        *byte
	Encoder       *byte
	Decoder       *byte
	Vocoder       *byte
	DataDir       *byte
	Lexicon       *byte
	FeatScale     float32
	TShift        float32
	TargetRMS     float32
	GuidanceScale float32
}

type cSherpaOfflineTtsPocketModelConfig struct {
	LMFlow                     *byte
	LMMain                     *byte
	Encoder                    *byte
	Decoder                    *byte
	TextConditioner            *byte
	VocabJSON                  *byte
	TokenScoresJSON            *byte
	VoiceEmbeddingCacheCap     int32
	_pad0                      int32
}

type cSherpaOfflineTtsSupertonicModelConfig struct {
	DurationPredictor *byte
	TextEncoder       *byte
	VectorEstimator   *byte
	Vocoder           *byte
	TTSJSON           *byte
	UnicodeIndexer    *byte
	VoiceStyle        *byte
}

type cSherpaOfflineTtsModelConfig struct {
	Vits       cSherpaOfflineTtsVitsModelConfig
	NumThreads int32
	Debug      int32
	Provider   *byte
	Matcha     cSherpaOfflineTtsMatchaModelConfig
	Kokoro     cSherpaOfflineTtsKokoroModelConfig
	Kitten     cSherpaOfflineTtsKittenModelConfig
	Zipvoice   cSherpaOfflineTtsZipvoiceModelConfig
	Pocket     cSherpaOfflineTtsPocketModelConfig
	Supertonic cSherpaOfflineTtsSupertonicModelConfig
}

type cSherpaOfflineTtsConfig struct {
	Model           cSherpaOfflineTtsModelConfig
	RuleFsts        *byte
	MaxNumSentences int32
	_pad0           int32
	RuleFars        *byte
	SilenceScale    float32
	_pad1           int32
}

type cSherpaGeneratedAudio struct {
	Samples    *float32
	N          int32
	SampleRate int32
}

type cSherpaGenerationConfig struct {
	SilenceScale                  float32
	Speed                         float32
	SID                           int32
	_pad0                         int32
	ReferenceAudio                *float32
	ReferenceAudioLen             int32
	ReferenceSampleRate           int32
	ReferenceText                 *byte
	NumSteps                      int32
	_pad1                         int32
	Extra                         *byte
	PhonemeCodepoints             *int32
	PhonemeCodepointsLens         *int32
	PhonemeCodepointsNumSentences int32
	_pad2                         int32
	Tokens                        **byte
	TokensLens                    *int32
	TokensNumSentences            int32
	_pad3                         int32
}

type sherpaNativeTTSEngine struct {
	ortHandle windows.Handle
	dllHandle windows.Handle

	procCreateTTS          uintptr
	procDestroyTTS         uintptr
	procSampleRate         uintptr
	procNumSpeakers        uintptr
	procGenerateWithConfig uintptr
	procDestroyAudio       uintptr

	mu          sync.Mutex
	tts         uintptr
	sampleRate  int
	numSpeakers int
	closed      bool
}

func isLocalTTSSupported() bool {
	return runtime.GOARCH == "amd64"
}

func loadNativeTTSEngine(runtimeDir, modelDir string) (LocalTTSEngine, error) {
	ortPath := filepath.Join(runtimeDir, "onnxruntime.dll")
	ortHandle, err := windows.LoadLibraryEx(ortPath, 0, windows.LOAD_WITH_ALTERED_SEARCH_PATH)
	if err != nil {
		return nil, fmt.Errorf("load onnxruntime.dll: %w", err)
	}

	dllPath := filepath.Join(runtimeDir, sherpaPrimaryTTSWinDL)
	handle, err := windows.LoadLibraryEx(dllPath, 0, windows.LOAD_WITH_ALTERED_SEARCH_PATH)
	if err != nil {
		_ = windows.FreeLibrary(ortHandle)
		return nil, fmt.Errorf("load sherpa-onnx-c-api.dll: %w", err)
	}

	freeLibs := func() {
		_ = windows.FreeLibrary(handle)
		_ = windows.FreeLibrary(ortHandle)
	}

	eng := &sherpaNativeTTSEngine{
		ortHandle: ortHandle,
		dllHandle: handle,
	}

	procs := []struct {
		name string
		dst  *uintptr
	}{
		{"SherpaOnnxCreateOfflineTts", &eng.procCreateTTS},
		{"SherpaOnnxDestroyOfflineTts", &eng.procDestroyTTS},
		{"SherpaOnnxOfflineTtsSampleRate", &eng.procSampleRate},
		{"SherpaOnnxOfflineTtsNumSpeakers", &eng.procNumSpeakers},
		{"SherpaOnnxOfflineTtsGenerateWithConfig", &eng.procGenerateWithConfig},
		{"SherpaOnnxDestroyOfflineTtsGeneratedAudio", &eng.procDestroyAudio},
	}
	for _, item := range procs {
		p, err := windows.GetProcAddress(handle, item.name)
		if err != nil {
			freeLibs()
			return nil, fmt.Errorf("lookup %s: %w", item.name, err)
		}
		*item.dst = p
	}

	modelFile := filepath.Join(modelDir, "model.onnx")
	if !fileExists(modelFile) {
		modelFile = filepath.Join(modelDir, "model.int8.onnx")
	}
	voicesFile := filepath.Join(modelDir, "voices.bin")
	tokensFile := filepath.Join(modelDir, "tokens.txt")

	var lexicons []string
	for _, name := range []string{"lexicon-us-en.txt", "lexicon-zh.txt"} {
		candidate := filepath.Join(modelDir, name)
		if fileExists(candidate) {
			lexicons = append(lexicons, candidate)
		}
	}
	var ruleFsts []string
	for _, name := range []string{"phone-zh.fst", "date-zh.fst", "number-zh.fst"} {
		candidate := filepath.Join(modelDir, name)
		if fileExists(candidate) {
			ruleFsts = append(ruleFsts, candidate)
		}
	}

	var keepAlive []any
	cstr := func(s string) (*byte, error) {
		if s == "" {
			return nil, nil
		}
		ptr, err := syscall.BytePtrFromString(s)
		if err != nil {
			return nil, err
		}
		keepAlive = append(keepAlive, ptr)
		return ptr, nil
	}

	modelC, err := cstr(modelFile)
	if err != nil {
		freeLibs()
		return nil, err
	}
	voicesC, err := cstr(voicesFile)
	if err != nil {
		freeLibs()
		return nil, err
	}
	tokensC, err := cstr(tokensFile)
	if err != nil {
		freeLibs()
		return nil, err
	}
	lexiconC, err := cstr(strings.Join(lexicons, ","))
	if err != nil {
		freeLibs()
		return nil, err
	}
	ruleFstsC, err := cstr(strings.Join(ruleFsts, ","))
	if err != nil {
		freeLibs()
		return nil, err
	}
	providerC, _ := cstr("cpu")

	threads := int32(runtime.NumCPU() / 2)
	if threads < 2 {
		threads = 2
	}
	if threads > 4 {
		threads = 4
	}

	cfg := cSherpaOfflineTtsConfig{
		Model: cSherpaOfflineTtsModelConfig{
			NumThreads: threads,
			Debug:      0,
			Provider:   providerC,
			Kokoro: cSherpaOfflineTtsKokoroModelConfig{
				Model:       modelC,
				Voices:      voicesC,
				Tokens:      tokensC,
				LengthScale: 1.0,
				Lexicon:     lexiconC,
			},
		},
		RuleFsts:        ruleFstsC,
		MaxNumSentences: 1,
		SilenceScale:    0.2,
	}

	ttsPtr, _, _ := syscall.SyscallN(eng.procCreateTTS, uintptr(unsafe.Pointer(&cfg)))
	runtime.KeepAlive(keepAlive)
	runtime.KeepAlive(&cfg)
	if ttsPtr == 0 {
		freeLibs()
		return nil, errors.New("SherpaOnnxCreateOfflineTts returned NULL (检查 Kokoro 模型文件是否完整)")
	}

	srRaw, _, _ := syscall.SyscallN(eng.procSampleRate, ttsPtr)
	spRaw, _, _ := syscall.SyscallN(eng.procNumSpeakers, ttsPtr)
	sr := int(int32(srRaw))
	if sr <= 0 {
		sr = 24000
	}
	sp := int(int32(spRaw))
	if sp <= 0 {
		sp = 1
	}

	eng.tts = ttsPtr
	eng.sampleRate = sr
	eng.numSpeakers = sp
	return eng, nil
}

func (e *sherpaNativeTTSEngine) SampleRate() int  { return e.sampleRate }
func (e *sherpaNativeTTSEngine) NumSpeakers() int { return e.numSpeakers }

func (e *sherpaNativeTTSEngine) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.closed = true
	if e.tts != 0 {
		syscall.SyscallN(e.procDestroyTTS, e.tts)
		e.tts = 0
	}
	if e.dllHandle != 0 {
		_ = windows.FreeLibrary(e.dllHandle)
		e.dllHandle = 0
	}
	if e.ortHandle != 0 {
		_ = windows.FreeLibrary(e.ortHandle)
		e.ortHandle = 0
	}
}

func (e *sherpaNativeTTSEngine) Synthesize(text string, sid int, speed float64) ([]float32, int, error) {
	textC, err := syscall.BytePtrFromString(text)
	if err != nil {
		return nil, 0, err
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed || e.tts == 0 {
		return nil, 0, errors.New("local TTS engine is closed")
	}

	genCfg := cSherpaGenerationConfig{
		SilenceScale: 0.2,
		Speed:        float32(speed),
		SID:          int32(sid),
	}

	audioPtr, _, _ := syscall.SyscallN(
		e.procGenerateWithConfig,
		e.tts,
		uintptr(unsafe.Pointer(textC)),
		uintptr(unsafe.Pointer(&genCfg)),
		0, // callback = NULL
		0, // arg = NULL
	)
	runtime.KeepAlive(textC)
	runtime.KeepAlive(&genCfg)
	if audioPtr == 0 {
		return nil, 0, errors.New("SherpaOnnxOfflineTtsGenerateWithConfig returned NULL")
	}
	defer syscall.SyscallN(e.procDestroyAudio, audioPtr)

	gen := (*cSherpaGeneratedAudio)(unsafe.Pointer(audioPtr))
	if gen.Samples == nil || gen.N <= 0 {
		return nil, 0, errors.New("SherpaOnnxOfflineTts generated empty samples")
	}
	sr := int(gen.SampleRate)
	if sr <= 0 {
		sr = e.sampleRate
	}
	raw := unsafe.Slice(gen.Samples, int(gen.N))
	out := make([]float32, len(raw))
	copy(out, raw)
	return out, sr, nil
}
