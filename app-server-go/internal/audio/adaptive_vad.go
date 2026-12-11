package audio

import (
	"encoding/binary"
	"math"
)

const (
	VADSampleRate = 16000
	vadFrameSize  = 512 // 32ms @ 16kHz (matches Silero VAD window_size)
)

// VADConfig controls speech boundary detection.
type VADConfig struct {
	Threshold          float32 // neural VAD speech probability threshold (default 0.45)
	MinSilenceDuration float32 // seconds of silence to close an utterance (default 0.55)
	MinSpeechDuration  float32 // minimum seconds for a valid utterance (default 0.35)
	MaxSpeechDuration  float32 // maximum seconds before encouraging a split (default 15.0)
	WindowSize         int32   // samples per VAD frame (default 512)
}

func normalizeVADConfig(cfg VADConfig) VADConfig {
	if cfg.Threshold <= 0 || cfg.Threshold >= 1 {
		cfg.Threshold = 0.45
	}
	if cfg.MinSilenceDuration <= 0 {
		cfg.MinSilenceDuration = 0.55
	}
	if cfg.MinSpeechDuration <= 0 {
		cfg.MinSpeechDuration = 0.35
	}
	if cfg.MaxSpeechDuration <= 0 {
		cfg.MaxSpeechDuration = 15.0
	}
	if cfg.WindowSize <= 0 {
		cfg.WindowSize = vadFrameSize
	}
	return cfg
}

// SpeechChunk represents one detected utterance segment at 16kHz mono 16-bit PCM.
type SpeechChunk struct {
	StartSample int64
	PCM16       []byte
}

// DurationSeconds returns the utterance duration in seconds at 16kHz mono PCM16.
func (c SpeechChunk) DurationSeconds() float64 {
	return float64(len(c.PCM16)/2) / float64(VADSampleRate)
}

// StartSeconds returns the utterance start offset in seconds at 16kHz.
func (c SpeechChunk) StartSeconds() float64 {
	return float64(c.StartSample) / float64(VADSampleRate)
}

// VADSession segments continuous 16kHz mono PCM16 into speech utterances.
type VADSession interface {
	AcceptPCM16(pcm []byte) []SpeechChunk
	Flush() []SpeechChunk
	IsSpeech() bool
	Close()
}

const (
	boundedVADStepBytes         = VADSampleRate * 2 / 10 // 100ms granularity for soft breath-cut & hard ceiling
	boundedVADExtraHardSeconds  = 5.0                    // hard ceiling = MaxSpeechDuration + 5s (e.g. 8s soft -> 13s hard)
	boundedVADBreathRMSRatio    = 0.42                   // dip below 42% of running speech RMS triggers clean breath cut
	boundedVADBreathRMSAbsolute = 0.015                  // absolute quiet dip threshold for soft cut
)

// boundedVADSession wraps any VADSession (including native sherpa-onnx Silero VAD,
// whose internal max_speech_duration only raises threshold to 0.90 instead of hard-splitting)
// to guarantee that continuous monologues are cleanly cut at natural breath dips within
// [MaxSpeechDuration, MaxSpeechDuration+5s] and never stall or overflow buffers for minutes.
type boundedVADSession struct {
	inner           VADSession
	softMaxSamples  int64
	hardMaxSamples  int64
	totalFedSamples int64
	speechStartSamp int64
	speechSamples   int64
	speechRMSAvg    float64
	speechRMSCount  int
	lastEmittedEnd  int64
}

func NewBoundedVAD(inner VADSession, cfg VADConfig) VADSession {
	if inner == nil {
		return nil
	}
	norm := normalizeVADConfig(cfg)
	if norm.MaxSpeechDuration <= 0 {
		return inner
	}
	softSamples := int64(math.Round(float64(norm.MaxSpeechDuration) * VADSampleRate))
	hardSamples := int64(math.Round((float64(norm.MaxSpeechDuration) + boundedVADExtraHardSeconds) * VADSampleRate))
	if softSamples <= 0 {
		return inner
	}
	return &boundedVADSession{
		inner:           inner,
		softMaxSamples:  softSamples,
		hardMaxSamples:  hardSamples,
		speechStartSamp: -1,
	}
}

func (b *boundedVADSession) resetSpeechTracking() {
	b.speechStartSamp = -1
	b.speechSamples = 0
	b.speechRMSAvg = 0
	b.speechRMSCount = 0
}

func (b *boundedVADSession) normalizeChunkTimestamps(chunks []SpeechChunk) []SpeechChunk {
	if len(chunks) == 0 {
		return chunks
	}
	// Compute total sample length of returned chunks so fallback rebasing stays exact.
	var totalOut int64
	for _, ck := range chunks {
		totalOut += int64(len(ck.PCM16) / 2)
	}
	cursor := b.totalFedSamples - totalOut
	if cursor < b.lastEmittedEnd {
		cursor = b.lastEmittedEnd
	}
	if cursor < 0 {
		cursor = 0
	}
	for i := range chunks {
		n := int64(len(chunks[i].PCM16) / 2)
		start := chunks[i].StartSample
		// Rebase if underlying VAD reset its sample clock on Flush() or drifted backward/ahead.
		if start < b.lastEmittedEnd || start > b.totalFedSamples {
			if i == 0 && b.speechStartSamp >= b.lastEmittedEnd && b.speechStartSamp <= b.totalFedSamples {
				start = b.speechStartSamp
			} else {
				start = cursor
			}
		}
		if start < b.lastEmittedEnd {
			start = b.lastEmittedEnd
		}
		chunks[i].StartSample = start
		cursor = start + n
		b.lastEmittedEnd = cursor
	}
	return chunks
}

func (b *boundedVADSession) AcceptPCM16(pcm []byte) []SpeechChunk {
	if len(pcm) < 2 {
		return nil
	}
	var out []SpeechChunk
	for off := 0; off < len(pcm); off += boundedVADStepBytes {
		end := off + boundedVADStepBytes
		if end > len(pcm) {
			end = len(pcm)
		}
		// Keep 16-bit sample alignment
		if (end-off)%2 != 0 {
			end--
		}
		if end <= off {
			break
		}
		sub := pcm[off:end]
		nSamples := int64(len(sub) / 2)

		cks := b.inner.AcceptPCM16(sub)
		b.totalFedSamples += nSamples
		if len(cks) > 0 {
			out = append(out, b.normalizeChunkTimestamps(cks)...)
			b.resetSpeechTracking()
			continue
		}

		if b.inner.IsSpeech() {
			if b.speechStartSamp < 0 {
				b.speechStartSamp = b.totalFedSamples - nSamples
				if b.speechStartSamp < b.lastEmittedEnd {
					b.speechStartSamp = b.lastEmittedEnd
				}
			}
			b.speechSamples += nSamples
			rms := ComputePCM16RMS(sub)
			if b.speechSamples < b.softMaxSamples {
				b.speechRMSCount++
				b.speechRMSAvg += (rms - b.speechRMSAvg) / float64(b.speechRMSCount)
			}

			shouldForceCut := false
			if b.speechSamples >= b.hardMaxSamples {
				shouldForceCut = true
			} else if b.speechSamples >= b.softMaxSamples {
				if rms <= boundedVADBreathRMSAbsolute || (b.speechRMSCount >= 10 && b.speechRMSAvg > 0 && rms <= b.speechRMSAvg*boundedVADBreathRMSRatio) {
					shouldForceCut = true
				}
			}

			if shouldForceCut {
				flushed := b.inner.Flush()
				if len(flushed) > 0 {
					out = append(out, b.normalizeChunkTimestamps(flushed)...)
				}
				b.resetSpeechTracking()
			}
		} else {
			b.resetSpeechTracking()
		}
	}
	return out
}

func (b *boundedVADSession) Flush() []SpeechChunk {
	flushed := b.inner.Flush()
	if len(flushed) > 0 {
		flushed = b.normalizeChunkTimestamps(flushed)
	}
	b.resetSpeechTracking()
	return flushed
}

func (b *boundedVADSession) IsSpeech() bool {
	return b.inner.IsSpeech()
}

func (b *boundedVADSession) Close() {
	b.inner.Close()
}

// PCM16ToFloat32 converts little-endian 16-bit signed PCM bytes into [-1, 1] float32 samples.
func PCM16ToFloat32(pcm []byte) []float32 {
	n := len(pcm) / 2
	if n == 0 {
		return nil
	}
	out := make([]float32, n)
	for i := 0; i < n; i++ {
		s := int16(binary.LittleEndian.Uint16(pcm[i*2 : i*2+2]))
		out[i] = float32(s) / 32768.0
	}
	return out
}

// Float32ToPCM16 converts [-1, 1] float32 samples into little-endian 16-bit signed PCM bytes.
func Float32ToPCM16(samples []float32) []byte {
	if len(samples) == 0 {
		return nil
	}
	out := make([]byte, len(samples)*2)
	for i, s := range samples {
		if s > 1.0 {
			s = 1.0
		} else if s < -1.0 {
			s = -1.0
		}
		var v int16
		if s < 0 {
			v = int16(s * 32768.0)
		} else {
			v = int16(s * 32767.0)
		}
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(v))
	}
	return out
}

// ComputePCM16RMS computes the normalized RMS amplitude [0, 1] of 16-bit mono PCM bytes.
func ComputePCM16RMS(pcm []byte) float64 {
	n := len(pcm) / 2
	if n == 0 {
		return 0
	}
	var sumSq float64
	for i := 0; i < n; i++ {
		s := float64(int16(binary.LittleEndian.Uint16(pcm[i*2:i*2+2]))) / 32768.0
		sumSq += s * s
	}
	return math.Sqrt(sumSq / float64(n))
}

// AdaptiveVAD is a zero-dependency pure-Go adaptive voice activity detector used
// on non-Windows platforms, in unit tests, and as a fallback before Silero VAD is installed.
type AdaptiveVAD struct {
	cfg VADConfig

	pending      []byte
	totalSamples int64

	noiseFloor    float64
	noiseSamples  int
	inSpeech      bool
	onsetFrames   int
	silenceFrames int
	preRoll       [][]byte

	curStartSample int64
	curBuf         []byte
}

// NewAdaptiveVAD constructs an AdaptiveVAD with dynamic ambient noise estimation
// and pre-roll padding so speech onset does not clip initial syllables.
func NewAdaptiveVAD(cfg VADConfig) *AdaptiveVAD {
	return &AdaptiveVAD{
		cfg:        normalizeVADConfig(cfg),
		noiseFloor: 0.008,
	}
}

func (v *AdaptiveVAD) IsSpeech() bool {
	return v.inSpeech
}

func (v *AdaptiveVAD) Close() {}

func (v *AdaptiveVAD) AcceptPCM16(pcm []byte) []SpeechChunk {
	if len(pcm) == 0 {
		return nil
	}
	// Keep 2-byte alignment
	evenLen := len(pcm) &^ 1
	v.pending = append(v.pending, pcm[:evenLen]...)

	frameBytes := int(v.cfg.WindowSize) * 2
	if frameBytes <= 0 {
		frameBytes = vadFrameSize * 2
	}
	frameSec := float64(frameBytes/2) / float64(VADSampleRate)
	minSilenceFrames := int(math.Ceil(float64(v.cfg.MinSilenceDuration) / frameSec))
	if minSilenceFrames < 3 {
		minSilenceFrames = 3
	}
	minSpeechBytes := int(float64(v.cfg.MinSpeechDuration)*float64(VADSampleRate)) * 2
	maxSpeechBytes := int(float64(v.cfg.MaxSpeechDuration)*float64(VADSampleRate)) * 2
	softMaxBytes := int(float64(v.cfg.MaxSpeechDuration)*0.8*float64(VADSampleRate)) * 2
	const maxPreRollFrames = 8 // ~256ms pre-roll

	var chunks []SpeechChunk
	for len(v.pending) >= frameBytes {
		frame := append([]byte(nil), v.pending[:frameBytes]...)
		v.pending = v.pending[frameBytes:]

		frameStart := v.totalSamples
		v.totalSamples += int64(frameBytes / 2)

		rms, zcr := analyzePCM16Frame(frame)
		speechThresh := math.Max(0.012, v.noiseFloor*2.5)
		// Human voiced speech typically has moderate energy and bounded ZCR (< 0.48).
		isFrameSpeech := rms >= speechThresh && zcr <= 0.55

		if !v.inSpeech {
			// Update ambient noise floor slowly during non-speech frames.
			if !isFrameSpeech || v.noiseSamples < 10 {
				alpha := 0.06
				if v.noiseSamples < 10 {
					alpha = 0.25
				}
				v.noiseFloor = (1-alpha)*v.noiseFloor + alpha*math.Min(rms, 0.05)
				if v.noiseFloor < 0.003 {
					v.noiseFloor = 0.003
				}
				v.noiseSamples++
			}

			if isFrameSpeech {
				v.onsetFrames++
			} else {
				v.onsetFrames = 0
			}

			v.preRoll = append(v.preRoll, frame)
			if len(v.preRoll) > maxPreRollFrames {
				v.preRoll = v.preRoll[len(v.preRoll)-maxPreRollFrames:]
			}

			if v.onsetFrames >= 2 {
				v.inSpeech = true
				v.silenceFrames = 0
				preSamples := int64(len(v.preRoll)-1) * int64(frameBytes/2)
				v.curStartSample = frameStart - preSamples
				if v.curStartSample < 0 {
					v.curStartSample = 0
				}
				v.curBuf = v.curBuf[:0]
				for _, pf := range v.preRoll {
					v.curBuf = append(v.curBuf, pf...)
				}
				v.preRoll = v.preRoll[:0]
			}
			continue
		}

		// Currently inside speech
		v.curBuf = append(v.curBuf, frame...)
		if isFrameSpeech {
			v.silenceFrames = 0
		} else {
			v.silenceFrames++
			// Slowly track background noise even during pauses
			v.noiseFloor = 0.98*v.noiseFloor + 0.02*math.Min(rms, 0.05)
		}

		// Soft-split near maxSpeechDuration on any short dip (~160ms) to avoid mid-word cuts.
		softSplit := len(v.curBuf) >= softMaxBytes && v.silenceFrames >= 5
		hardSplit := len(v.curBuf) >= maxSpeechBytes
		pauseSplit := v.silenceFrames >= minSilenceFrames

		if pauseSplit || softSplit || hardSplit {
			// Trim excessive trailing silence while keeping ~128ms natural tail
			trimFrames := v.silenceFrames - 4
			if trimFrames < 0 {
				trimFrames = 0
			}
			keepBytes := len(v.curBuf) - trimFrames*frameBytes
			if keepBytes < 0 {
				keepBytes = 0
			}
			if keepBytes >= minSpeechBytes {
				out := append([]byte(nil), v.curBuf[:keepBytes]...)
				chunks = append(chunks, SpeechChunk{
					StartSample: v.curStartSample,
					PCM16:       out,
				})
			}
			v.inSpeech = false
			v.onsetFrames = 0
			v.silenceFrames = 0
			v.curBuf = v.curBuf[:0]
			v.preRoll = v.preRoll[:0]
		}
	}

	return chunks
}

func (v *AdaptiveVAD) Flush() []SpeechChunk {
	minSpeechBytes := int(float64(v.cfg.MinSpeechDuration)*float64(VADSampleRate)) * 2
	if len(v.pending) >= 2 && v.inSpeech {
		v.curBuf = append(v.curBuf, v.pending[:len(v.pending)&^1]...)
		v.pending = v.pending[:0]
	}
	var chunks []SpeechChunk
	if v.inSpeech && len(v.curBuf) >= minSpeechBytes {
		chunks = append(chunks, SpeechChunk{
			StartSample: v.curStartSample,
			PCM16:       append([]byte(nil), v.curBuf...),
		})
	}
	v.inSpeech = false
	v.onsetFrames = 0
	v.silenceFrames = 0
	v.curBuf = v.curBuf[:0]
	v.preRoll = v.preRoll[:0]
	return chunks
}

func analyzePCM16Frame(frame []byte) (rms float64, zcr float64) {
	n := len(frame) / 2
	if n == 0 {
		return 0, 0
	}
	var sumSq float64
	var prev int16
	crossings := 0
	for i := 0; i < n; i++ {
		s := int16(binary.LittleEndian.Uint16(frame[i*2 : i*2+2]))
		f := float64(s) / 32768.0
		sumSq += f * f
		if i > 0 && ((s >= 0 && prev < 0) || (s < 0 && prev >= 0)) {
			crossings++
		}
		prev = s
	}
	rms = math.Sqrt(sumSq / float64(n))
	zcr = float64(crossings) / float64(n)
	return rms, zcr
}
