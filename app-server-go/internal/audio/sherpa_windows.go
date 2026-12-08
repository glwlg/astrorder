//go:build windows

package audio

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Exact C ABI struct definitions matching sherpa-onnx v2.0.3 sherpa-onnx/c-api/c-api.h (x64).

type cSherpaSileroVadModelConfig struct {
	Model              *byte
	Threshold          float32
	MinSilenceDuration float32
	MinSpeechDuration  float32
	WindowSize         int32
	MaxSpeechDuration  float32
}

type cSherpaTenVadModelConfig struct {
	Model              *byte
	Threshold          float32
	MinSilenceDuration float32
	MinSpeechDuration  float32
	WindowSize         int32
	MaxSpeechDuration  float32
}

type cSherpaVadModelConfig struct {
	SileroVad  cSherpaSileroVadModelConfig
	SampleRate int32
	NumThreads int32
	Provider   *byte
	Debug      int32
	TenVad     cSherpaTenVadModelConfig
}

type cSherpaSpeechSegment struct {
	Start   int64
	Samples *float32
	N       int32
}

type cSherpaSpeakerEmbeddingExtractorConfig struct {
	Model      *byte
	NumThreads int32
	Debug      int32
	Provider   *byte
}

type sherpaNativeEngine struct {
	ortHandle windows.Handle
	dllHandle windows.Handle

	vadModelPath     string
	speakerModelPath string

	// VAD procs
	procCreateVAD            uintptr
	procDestroyVAD           uintptr
	procVADAcceptWaveform    uintptr
	procVADEmpty             uintptr
	procVADDetected          uintptr
	procVADPop               uintptr
	procVADFront             uintptr
	procDestroySpeechSegment uintptr
	procVADFlush             uintptr

	// Speaker embedding procs
	procCreateExtractor  uintptr
	procDestroyExtractor uintptr
	procExtractorDim     uintptr
	procCreateStream     uintptr
	procDestroyStream    uintptr
	procAcceptWaveform   uintptr
	procInputFinished    uintptr
	procIsReady          uintptr
	procComputeEmbedding uintptr
	procDestroyEmbedding uintptr

	extMu     sync.Mutex
	extractor uintptr
	embDim    int
	closed    bool
}

func loadNativeVoiceprintEngine(runtimeDir, vadModelPath, speakerModelPath string) (VoiceprintEngine, error) {
	// Windows 11 ships an older C:\Windows\System32\onnxruntime.dll (e.g. 1.17.1) that can
	// shadow the plugin's newer onnxruntime.dll unless we explicitly pre-load our sibling DLL
	// by full path before loading sherpa-onnx-c-api.dll.
	ortPath := runtimeDir + `\` + "onnxruntime.dll"
	ortHandle, err := windows.LoadLibraryEx(ortPath, 0, windows.LOAD_WITH_ALTERED_SEARCH_PATH)
	if err != nil {
		return nil, fmt.Errorf("load onnxruntime.dll: %w", err)
	}

	dllPath := runtimeDir + `\` + "sherpa-onnx-c-api.dll"
	handle, err := windows.LoadLibraryEx(dllPath, 0, windows.LOAD_WITH_ALTERED_SEARCH_PATH)
	if err != nil {
		_ = windows.FreeLibrary(ortHandle)
		return nil, fmt.Errorf("load sherpa-onnx-c-api.dll: %w", err)
	}

	freeLibs := func() {
		_ = windows.FreeLibrary(handle)
		_ = windows.FreeLibrary(ortHandle)
	}

	lookup := func(name string) (uintptr, error) {
		p, err := windows.GetProcAddress(handle, name)
		if err != nil {
			return 0, fmt.Errorf("lookup %s: %w", name, err)
		}
		return p, nil
	}

	eng := &sherpaNativeEngine{
		ortHandle:        ortHandle,
		dllHandle:        handle,
		vadModelPath:     vadModelPath,
		speakerModelPath: speakerModelPath,
	}

	var procs = []struct {
		name string
		dst  *uintptr
	}{
		{"SherpaOnnxCreateVoiceActivityDetector", &eng.procCreateVAD},
		{"SherpaOnnxDestroyVoiceActivityDetector", &eng.procDestroyVAD},
		{"SherpaOnnxVoiceActivityDetectorAcceptWaveform", &eng.procVADAcceptWaveform},
		{"SherpaOnnxVoiceActivityDetectorEmpty", &eng.procVADEmpty},
		{"SherpaOnnxVoiceActivityDetectorDetected", &eng.procVADDetected},
		{"SherpaOnnxVoiceActivityDetectorPop", &eng.procVADPop},
		{"SherpaOnnxVoiceActivityDetectorFront", &eng.procVADFront},
		{"SherpaOnnxDestroySpeechSegment", &eng.procDestroySpeechSegment},
		{"SherpaOnnxVoiceActivityDetectorFlush", &eng.procVADFlush},
		{"SherpaOnnxCreateSpeakerEmbeddingExtractor", &eng.procCreateExtractor},
		{"SherpaOnnxDestroySpeakerEmbeddingExtractor", &eng.procDestroyExtractor},
		{"SherpaOnnxSpeakerEmbeddingExtractorDim", &eng.procExtractorDim},
		{"SherpaOnnxSpeakerEmbeddingExtractorCreateStream", &eng.procCreateStream},
		{"SherpaOnnxDestroyOnlineStream", &eng.procDestroyStream},
		{"SherpaOnnxOnlineStreamAcceptWaveform", &eng.procAcceptWaveform},
		{"SherpaOnnxOnlineStreamInputFinished", &eng.procInputFinished},
		{"SherpaOnnxSpeakerEmbeddingExtractorIsReady", &eng.procIsReady},
		{"SherpaOnnxSpeakerEmbeddingExtractorComputeEmbedding", &eng.procComputeEmbedding},
		{"SherpaOnnxSpeakerEmbeddingExtractorDestroyEmbedding", &eng.procDestroyEmbedding},
	}

	for _, item := range procs {
		p, err := lookup(item.name)
		if err != nil {
			freeLibs()
			return nil, err
		}
		*item.dst = p
	}

	// Initialize shared 3D-Speaker CAM++ embedding extractor immediately so bad models fail fast.
	modelC, err := syscall.BytePtrFromString(speakerModelPath)
	if err != nil {
		freeLibs()
		return nil, err
	}
	providerC, _ := syscall.BytePtrFromString("cpu")
	cfg := cSherpaSpeakerEmbeddingExtractorConfig{
		Model:      modelC,
		NumThreads: 2,
		Debug:      0,
		Provider:   providerC,
	}
	ext, _, _ := syscall.SyscallN(eng.procCreateExtractor, uintptr(unsafe.Pointer(&cfg)))
	runtime.KeepAlive(modelC)
	runtime.KeepAlive(providerC)
	runtime.KeepAlive(&cfg)
	if ext == 0 {
		freeLibs()
		return nil, errors.New("SherpaOnnxCreateSpeakerEmbeddingExtractor returned NULL")
	}

	dimRaw, _, _ := syscall.SyscallN(eng.procExtractorDim, ext)
	dim := int(int32(dimRaw))
	if dim <= 0 {
		syscall.SyscallN(eng.procDestroyExtractor, ext)
		freeLibs()
		return nil, fmt.Errorf("invalid speaker embedding dimension: %d", dim)
	}

	eng.extractor = ext
	eng.embDim = dim
	return eng, nil
}

func (e *sherpaNativeEngine) EmbeddingDim() int {
	return e.embDim
}

func (e *sherpaNativeEngine) Close() {
	e.extMu.Lock()
	defer e.extMu.Unlock()
	if e.closed {
		return
	}
	e.closed = true
	if e.extractor != 0 {
		syscall.SyscallN(e.procDestroyExtractor, e.extractor)
		e.extractor = 0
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

func (e *sherpaNativeEngine) ExtractEmbedding(pcm16 []byte) ([]float32, error) {
	samples := PCM16ToFloat32(pcm16)
	if len(samples) < VADSampleRate/5 { // < 200ms cannot produce reliable embedding
		return nil, errors.New("audio segment too short for voiceprint extraction")
	}

	e.extMu.Lock()
	defer e.extMu.Unlock()
	if e.closed || e.extractor == 0 {
		return nil, errors.New("voiceprint engine is closed")
	}

	stream, _, _ := syscall.SyscallN(e.procCreateStream, e.extractor)
	if stream == 0 {
		return nil, errors.New("failed to create speaker embedding stream")
	}
	defer syscall.SyscallN(e.procDestroyStream, stream)

	syscall.SyscallN(
		e.procAcceptWaveform,
		stream,
		uintptr(int32(VADSampleRate)),
		uintptr(unsafe.Pointer(&samples[0])),
		uintptr(int32(len(samples))),
	)
	runtime.KeepAlive(samples)
	syscall.SyscallN(e.procInputFinished, stream)

	ready, _, _ := syscall.SyscallN(e.procIsReady, e.extractor, stream)
	if int32(ready) == 0 {
		return nil, errors.New("speaker embedding stream not ready")
	}

	embPtr, _, _ := syscall.SyscallN(e.procComputeEmbedding, e.extractor, stream)
	if embPtr == 0 {
		return nil, errors.New("failed to compute speaker embedding")
	}
	defer syscall.SyscallN(e.procDestroyEmbedding, embPtr)

	rawSlice := unsafe.Slice((*float32)(unsafe.Pointer(embPtr)), e.embDim)
	out := make([]float32, e.embDim)
	copy(out, rawSlice)
	return L2Normalize(out), nil
}

func (e *sherpaNativeEngine) NewVAD(opts VADConfig) (VADSession, error) {
	cfg := normalizeVADConfig(opts)

	e.extMu.Lock()
	closed := e.closed
	e.extMu.Unlock()
	if closed {
		return nil, errors.New("voiceprint engine is closed")
	}

	modelC, err := syscall.BytePtrFromString(e.vadModelPath)
	if err != nil {
		return nil, err
	}
	providerC, _ := syscall.BytePtrFromString("cpu")

	nativeCfg := cSherpaVadModelConfig{
		SileroVad: cSherpaSileroVadModelConfig{
			Model:              modelC,
			Threshold:          cfg.Threshold,
			MinSilenceDuration: cfg.MinSilenceDuration,
			MinSpeechDuration:  cfg.MinSpeechDuration,
			WindowSize:         cfg.WindowSize,
			MaxSpeechDuration:  cfg.MaxSpeechDuration,
		},
		SampleRate: VADSampleRate,
		NumThreads: 1,
		Provider:   providerC,
		Debug:      0,
	}

	// Go runtime/internal/syscall/windows asmstdcall loads first 4 args into both
	// general-purpose registers (CX, DX, R8, R9) and XMM0..XMM3 on windows/amd64,
	// so float32 buffer_size_in_seconds (30.0f) arrives in XMM1 per Win64 ABI.
	bufSeconds := float32(60.0)
	handle, _, _ := syscall.SyscallN(
		e.procCreateVAD,
		uintptr(unsafe.Pointer(&nativeCfg)),
		uintptr(math.Float32bits(bufSeconds)),
	)
	runtime.KeepAlive(modelC)
	runtime.KeepAlive(providerC)
	runtime.KeepAlive(&nativeCfg)
	if handle == 0 {
		return nil, errors.New("SherpaOnnxCreateVoiceActivityDetector returned NULL")
	}

	return &sherpaVADSession{
		eng:        e,
		handle:     handle,
		windowSize: int(cfg.WindowSize),
	}, nil
}

type sherpaVADSession struct {
	mu         sync.Mutex
	eng        *sherpaNativeEngine
	handle     uintptr
	windowSize int
	pending    []float32
}

func (s *sherpaVADSession) AcceptPCM16(pcm []byte) []SpeechChunk {
	samples := PCM16ToFloat32(pcm)
	if len(samples) == 0 {
		return nil
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handle == 0 {
		return nil
	}

	s.pending = append(s.pending, samples...)
	win := s.windowSize
	if win <= 0 {
		win = vadFrameSize
	}
	for len(s.pending) >= win {
		chunk := s.pending[:win]
		syscall.SyscallN(
			s.eng.procVADAcceptWaveform,
			s.handle,
			uintptr(unsafe.Pointer(&chunk[0])),
			uintptr(int32(win)),
		)
		runtime.KeepAlive(chunk)
		s.pending = s.pending[win:]
	}
	return s.drainLocked()
}

func (s *sherpaVADSession) Flush() []SpeechChunk {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handle == 0 {
		return nil
	}
	if len(s.pending) > 0 {
		win := s.windowSize
		if win <= 0 {
			win = vadFrameSize
		}
		padded := make([]float32, win)
		copy(padded, s.pending)
		syscall.SyscallN(
			s.eng.procVADAcceptWaveform,
			s.handle,
			uintptr(unsafe.Pointer(&padded[0])),
			uintptr(int32(win)),
		)
		runtime.KeepAlive(padded)
		s.pending = s.pending[:0]
	}
	syscall.SyscallN(s.eng.procVADFlush, s.handle)
	return s.drainLocked()
}

func (s *sherpaVADSession) drainLocked() []SpeechChunk {
	var out []SpeechChunk
	for {
		empty, _, _ := syscall.SyscallN(s.eng.procVADEmpty, s.handle)
		if int32(empty) != 0 {
			break
		}
		segPtr, _, _ := syscall.SyscallN(s.eng.procVADFront, s.handle)
		if segPtr != 0 {
			seg := (*cSherpaSpeechSegment)(unsafe.Pointer(segPtr))
			if seg.Start >= 0 && seg.N > 0 && seg.Samples != nil {
				floats := unsafe.Slice(seg.Samples, int(seg.N))
				out = append(out, SpeechChunk{
					StartSample: seg.Start,
					PCM16:       Float32ToPCM16(floats),
				})
			}
			syscall.SyscallN(s.eng.procDestroySpeechSegment, segPtr)
		}
		syscall.SyscallN(s.eng.procVADPop, s.handle)
	}
	return out
}

func (s *sherpaVADSession) IsSpeech() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handle == 0 {
		return false
	}
	v, _, _ := syscall.SyscallN(s.eng.procVADDetected, s.handle)
	return int32(v) != 0
}

func (s *sherpaVADSession) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handle != 0 {
		syscall.SyscallN(s.eng.procDestroyVAD, s.handle)
		s.handle = 0
	}
}
