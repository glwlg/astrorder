package audio

import (
	"context"
	"math"
	"strings"
	"sync"
)

const (
	earlyWindowBytes      = (VADSampleRate * 30 / 1000) * 2 // 30ms @ 16kHz PCM16 mono = 960 bytes
	earlyDefaultPauseMs   = 240
	earlyVoiceMarginDB    = 12.0
	earlyVoiceMinDB       = -45.0
	earlyQuietMarginDB    = 6.0
	earlyQuietFloorDB     = -52.0
	earlyMaxBufferedBytes = VADSampleRate * 2 * 18 // 18s safety cap
)

type earlyResult struct {
	text string
	err  error
}

// earlyTranscriber implements speculative end-of-utterance transcription for local zero-cost ASR.
// Once speech is followed by `pauseMs` (~240ms) of room-level quiet, it kicks off TranscribePCM
// in the background before the VAD's longer hangover (~620ms) finishes. If the user resumes
// speaking (even softly), the speculative result is discarded cleanly; otherwise Take() reuses
// the already-computed transcript and shaves 300-500ms off perceived voice latency.
type earlyTranscriber struct {
	transcribe func(ctx context.Context, pcm []byte) (string, error)
	pauseBytes int

	mu             sync.Mutex
	noiseDB        float64
	heardVoice     bool
	quietBytes     int
	speechBuf      []byte
	rest           []byte
	specValid      bool
	specCancel     context.CancelFunc
	specDone       chan earlyResult
	specStarted    int
	specUsed       int
	specDiscarded  int
}

func newEarlyTranscriber(pauseMs int, fn func(ctx context.Context, pcm []byte) (string, error)) *earlyTranscriber {
	if pauseMs <= 0 {
		pauseMs = earlyDefaultPauseMs
	}
	return &earlyTranscriber{
		transcribe: fn,
		pauseBytes: (VADSampleRate * pauseMs / 1000) * 2,
		noiseDB:    -60.0,
		speechBuf:  make([]byte, 0, VADSampleRate*2*4),
	}
}

func pcmWindowDBFS(window []byte) float64 {
	rms := ComputePCM16RMS(window)
	if rms <= 1e-9 {
		return -96.0
	}
	return 20.0 * math.Log10(rms)
}

func (e *earlyTranscriber) classifyLocked(window []byte) string {
	db := pcmWindowDBFS(window)
	if db > math.Max(earlyVoiceMinDB, e.noiseDB+earlyVoiceMarginDB) {
		return "voice"
	}
	sound := db > math.Max(earlyQuietFloorDB, e.noiseDB+earlyQuietMarginDB)
	// Before voice starts, adapt noise floor freely; after voice starts, only true quiet updates it
	// so a soft trailing word never lifts the floor over itself.
	if !e.heardVoice || !sound {
		e.noiseDB = 0.95*e.noiseDB + 0.05*db
	}
	if sound {
		return "sound"
	}
	return "quiet"
}

// Feed ingests live 16kHz PCM16 audio frames as they arrive from the mic stream.
func (e *earlyTranscriber) Feed(ctx context.Context, chunk []byte) {
	if e == nil || e.transcribe == nil || len(chunk) == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()

	data := chunk
	if len(e.rest) > 0 {
		data = append(append([]byte(nil), e.rest...), chunk...)
		e.rest = e.rest[:0]
	}
	whole := len(data) - (len(data) % earlyWindowBytes)
	if whole < len(data) {
		e.rest = append(e.rest[:0], data[whole:]...)
	}

	for off := 0; off < whole; off += earlyWindowBytes {
		win := data[off : off+earlyWindowBytes]
		level := e.classifyLocked(win)
		if level == "quiet" || (level == "sound" && !e.heardVoice) {
			if e.heardVoice {
				e.quietBytes += len(win)
				if len(e.speechBuf)+len(win) <= earlyMaxBufferedBytes {
					e.speechBuf = append(e.speechBuf, win...)
				}
			}
			continue
		}
		if level == "voice" {
			e.heardVoice = true
		}
		e.quietBytes = 0
		if len(e.speechBuf)+len(win) <= earlyMaxBufferedBytes {
			e.speechBuf = append(e.speechBuf, win...)
		}
		// User resumed talking (even softly) -> invalidate any speculative run immediately!
		if e.specValid {
			e.specValid = false
			e.specDiscarded++
			if e.specCancel != nil {
				e.specCancel()
				e.specCancel = nil
			}
			e.specDone = nil
		}
	}

	// Trigger speculative local transcription once quiet pause passes threshold and enough speech accumulated.
	minSpeechBytes := (VADSampleRate / 4) * 2
	if e.heardVoice && e.quietBytes >= e.pauseBytes && !e.specValid && len(e.speechBuf) >= minSpeechBytes {
		// Trim trailing silence beyond 100ms so ASR sees crisp speech without dead tail.
		trimTail := e.quietBytes - (VADSampleRate/10)*2
		snapLen := len(e.speechBuf)
		if trimTail > 0 && snapLen-trimTail >= minSpeechBytes {
			snapLen -= trimTail
		}
		snap := append([]byte(nil), e.speechBuf[:snapLen]...)
		runCtx, cancel := context.WithCancel(ctx)
		doneCh := make(chan earlyResult, 1)
		e.specValid = true
		e.specCancel = cancel
		e.specDone = doneCh
		e.specStarted++

		go func() {
			defer cancel()
			text, err := e.transcribe(runCtx, snap)
			doneCh <- earlyResult{text: strings.TrimSpace(text), err: err}
		}()
	}
}

// Take returns the speculative transcript if it covers the entire closed utterance without
// subsequent speech. Regardless of hit or miss, it resets utterance buffers for the next turn.
func (e *earlyTranscriber) Take(ctx context.Context) (string, bool) {
	if e == nil {
		return "", false
	}
	e.mu.Lock()
	valid := e.specValid
	doneCh := e.specDone
	cancel := e.specCancel
	e.resetUtteranceLocked(false)
	e.mu.Unlock()

	if !valid || doneCh == nil {
		if cancel != nil {
			cancel()
		}
		return "", false
	}

	select {
	case res := <-doneCh:
		if cancel != nil {
			cancel()
		}
		if res.err != nil || strings.TrimSpace(res.text) == "" {
			return "", false
		}
		e.mu.Lock()
		e.specUsed++
		e.mu.Unlock()
		return res.text, true
	case <-ctx.Done():
		if cancel != nil {
			cancel()
		}
		return "", false
	}
}

// Reset cancels any in-flight speculative transcription and clears utterance buffers (e.g. on mute).
func (e *earlyTranscriber) Reset() {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.resetUtteranceLocked(true)
	e.mu.Unlock()
}

func (e *earlyTranscriber) resetUtteranceLocked(cancelActive bool) {
	e.heardVoice = false
	e.quietBytes = 0
	e.speechBuf = e.speechBuf[:0]
	e.rest = e.rest[:0]
	e.specValid = false
	if cancelActive && e.specCancel != nil {
		e.specCancel()
	}
	e.specCancel = nil
	e.specDone = nil
}
