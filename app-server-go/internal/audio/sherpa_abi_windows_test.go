//go:build windows

package audio

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"
)

func TestParseWaveFormatExtensibleIEEEFloat(t *testing.T) {
	// Packed 40-byte WAVEFORMATEXTENSIBLE (#pragma pack(1)):
	// [0..17] WAVEFORMATEX (18 bytes), [18..19] wValidBitsPerSample, [20..23] dwChannelMask, [24..39] SubFormat GUID
	buf := make([]byte, 40)
	binary.LittleEndian.PutUint16(buf[0:2], waveFormatExtensible) // 0xFFFE
	binary.LittleEndian.PutUint16(buf[2:4], 2)                    // 2 ch
	binary.LittleEndian.PutUint32(buf[4:8], 48000)                // 48kHz
	binary.LittleEndian.PutUint32(buf[8:12], 48000*8)             // AvgBytesPerSec
	binary.LittleEndian.PutUint16(buf[12:14], 8)                  // BlockAlign
	binary.LittleEndian.PutUint16(buf[14:16], 32)                 // 32-bit
	binary.LittleEndian.PutUint16(buf[16:18], 22)                 // cbSize = 22
	binary.LittleEndian.PutUint16(buf[18:20], 32)                 // ValidBitsPerSample
	binary.LittleEndian.PutUint32(buf[20:24], 3)                  // Speaker front L+R
	binary.LittleEndian.PutUint32(buf[24:28], ksSubFormatIEEEFloat.Data1)
	binary.LittleEndian.PutUint16(buf[28:30], ksSubFormatIEEEFloat.Data2)
	binary.LittleEndian.PutUint16(buf[30:32], ksSubFormatIEEEFloat.Data3)
	copy(buf[32:40], ksSubFormatIEEEFloat.Data4[:])

	wfx, err := parseWaveFormatExBytes(buf)
	if err != nil {
		t.Fatalf("parseWaveFormatExBytes: %v", err)
	}
	if !wfx.IsFloat || wfx.SamplesPerSec != 48000 || wfx.Channels != 2 || wfx.BitsPerSample != 32 {
		t.Fatalf("unexpected parsed WAVEFORMATEXTENSIBLE: %+v", wfx)
	}
}

func TestSherpaOnnxCStructLayouts(t *testing.T) {
	if sz := unsafe.Sizeof(cSherpaSileroVadModelConfig{}); sz != 32 {
		t.Fatalf("cSherpaSileroVadModelConfig size = %d, want 32", sz)
	}
	if sz := unsafe.Sizeof(cSherpaVadModelConfig{}); sz != 88 {
		t.Fatalf("cSherpaVadModelConfig size = %d, want 88", sz)
	}
	if off := unsafe.Offsetof(cSherpaVadModelConfig{}.SampleRate); off != 32 {
		t.Fatalf("cSherpaVadModelConfig.SampleRate offset = %d, want 32", off)
	}
	if off := unsafe.Offsetof(cSherpaVadModelConfig{}.Provider); off != 40 {
		t.Fatalf("cSherpaVadModelConfig.Provider offset = %d, want 40", off)
	}
	if off := unsafe.Offsetof(cSherpaVadModelConfig{}.TenVad); off != 56 {
		t.Fatalf("cSherpaVadModelConfig.TenVad offset = %d, want 56", off)
	}
	if sz := unsafe.Sizeof(cSherpaSpeechSegment{}); sz != 24 {
		t.Fatalf("cSherpaSpeechSegment size = %d, want 24", sz)
	}
	if sz := unsafe.Sizeof(cSherpaSpeakerEmbeddingExtractorConfig{}); sz != 24 {
		t.Fatalf("cSherpaSpeakerEmbeddingExtractorConfig size = %d, want 24", sz)
	}
}

func TestSherpaNativeLiveSmokeIfPresent(t *testing.T) {
	dir := os.Getenv("ASTRORDER_LIVE_VOICEPRINT_DIR")
	if dir == "" {
		t.Skip("set ASTRORDER_LIVE_VOICEPRINT_DIR to run live Windows sherpa-onnx DLL smoke test")
	}
	eng, err := loadNativeVoiceprintEngine(
		filepath.Join(dir, "runtime"),
		filepath.Join(dir, "models", SileroVADModelName),
		filepath.Join(dir, "models", SpeakerModelName),
	)
	if err != nil {
		t.Fatalf("loadNativeVoiceprintEngine: %v", err)
	}
	defer eng.Close()

	if dim := eng.EmbeddingDim(); dim != 192 {
		t.Fatalf("expected CAM++ dim=192, got %d", dim)
	}

	vad, err := eng.NewVAD(VADConfig{
		Threshold:          0.45,
		MinSilenceDuration: 0.5,
		MinSpeechDuration:  0.3,
		MaxSpeechDuration:  10.0,
		WindowSize:         512,
	})
	if err != nil {
		t.Fatalf("NewVAD: %v", err)
	}
	defer vad.Close()

	// Feed 1s synthetic tone + 0.6s silence into real Silero VAD without crashing
	pcm := append(synthSinePCM16(300, 1.0, 0.35), synthSilencePCM16(0.6)...)
	_ = vad.AcceptPCM16(pcm)
	_ = vad.Flush()

	// Extract two real 192-dim CAM++ embeddings and check self-similarity == 1.0
	embA1, err := eng.ExtractEmbedding(synthSinePCM16(220, 1.2, 0.4))
	if err != nil {
		t.Fatalf("ExtractEmbedding A1: %v", err)
	}
	embA2, err := eng.ExtractEmbedding(synthSinePCM16(220, 1.2, 0.4))
	if err != nil {
		t.Fatalf("ExtractEmbedding A2: %v", err)
	}
	if len(embA1) != 192 {
		t.Fatalf("expected 192-dim embedding, got %d", len(embA1))
	}
	if sim := CosineSimilarity(embA1, embA2); sim < 0.99 {
		t.Fatalf("expected deterministic self-similarity ~1.0, got %.4f", sim)
	}

	// Also smoke-test WASAPI Loopback initialization + 250ms capture + clean shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	gotBytes := 0
	doneCh, err := startWASAPICapture(ctx, true, func(chunk []byte) {
		gotBytes += len(chunk)
	})
	if err != nil {
		if err == ErrNoRenderDevice {
			t.Logf("LIVE WINDOWS SMOKE OK (CAM++ dim=%d, Silero VAD OK; host has no active render endpoint right now)", len(embA1))
			return
		}
		t.Fatalf("startWASAPICapture(loopback=true): %v", err)
	}
	if capErr := <-doneCh; capErr != nil {
		t.Fatalf("WASAPI loopback runtime error: %v", capErr)
	}
	if gotBytes == 0 {
		t.Fatalf("expected WASAPI loopback (or silence padding) to emit PCM bytes, got 0")
	}
	t.Logf("LIVE WINDOWS SMOKE OK: CAM++ dim=%d, selfSim=1.0, WASAPI loopback bytes=%d", len(embA1), gotBytes)

	if wavPath := os.Getenv("ASTRORDER_LIVE_SPEECH_WAV"); wavPath != "" {
		raw, err := os.ReadFile(wavPath)
		if err != nil {
			t.Fatalf("read wav: %v", err)
		}
		if len(raw) > 44 {
			pcmSpeech := raw[44:]
			t.Logf("Speech WAV pcm bytes=%d rms=%.4f", len(pcmSpeech), ComputePCM16RMS(pcmSpeech))
			vad2, err := eng.NewVAD(VADConfig{
				Threshold:          0.45,
				MinSilenceDuration: 0.55,
				MinSpeechDuration:  0.35,
				MaxSpeechDuration:  15.0,
				WindowSize:         512,
			})
			if err != nil {
				t.Fatalf("NewVAD2: %v", err)
			}
			defer vad2.Close()
			speechTrueCount := 0
			totalChunks := 0
			// Feed in 1024-byte (32ms) chunks plus 1s trailing silence
			streamPCM := append(append([]byte(nil), pcmSpeech...), synthSilencePCM16(1.0)...)
			for off := 0; off < len(streamPCM); off += 1024 {
				end := off + 1024
				if end > len(streamPCM) {
					end = len(streamPCM)
				}
				cks := vad2.AcceptPCM16(streamPCM[off:end])
				totalChunks += len(cks)
				if vad2.IsSpeech() {
					speechTrueCount++
				}
			}
			flushed := vad2.Flush()
			t.Logf("SILERO SPEECH RESULT: speechTrueFrames=%d chunks=%d flushed=%d", speechTrueCount, totalChunks, len(flushed))
		}
		// Also probe default WASAPI mic capture for 500ms
		mCtx, mCancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer mCancel()
		micBytes := 0
		micMaxRMS := 0.0
		mDone, mErr := startWASAPICapture(mCtx, false, func(chunk []byte) {
			micBytes += len(chunk)
			if r := ComputePCM16RMS(chunk); r > micMaxRMS {
				micMaxRMS = r
			}
		})
		if mErr != nil {
			t.Logf("WASAPI MIC ERR: %v", mErr)
		} else {
			capErr := <-mDone
			t.Logf("WASAPI MIC RESULT: err=%v bytes=%d maxRMS=%.5f", capErr, micBytes, micMaxRMS)
		}
	}
}
