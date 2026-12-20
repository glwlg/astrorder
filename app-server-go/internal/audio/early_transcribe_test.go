package audio

import (
	"context"
	"encoding/binary"
	"math"
	"sync/atomic"
	"testing"
	"time"
)

func synthPCM16Tone(ms int, amp float64) []byte {
	n := VADSampleRate * ms / 1000
	buf := make([]byte, n*2)
	for i := 0; i < n; i++ {
		v := math.Sin(2*math.Pi*440*float64(i)/float64(VADSampleRate)) * amp
		s := int16(v * 32767)
		binary.LittleEndian.PutUint16(buf[i*2:], uint16(s))
	}
	return buf
}

func TestEarlyTranscriberSpeculativeReuseAndDiscardOnContinuation(t *testing.T) {
	var calls atomic.Int32
	et := newEarlyTranscriber(240, func(ctx context.Context, pcm []byte) (string, error) {
		calls.Add(1)
		select {
		case <-time.After(15 * time.Millisecond):
			return "向下滚动", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})

	ctx := context.Background()
	voice := synthPCM16Tone(400, 0.35)
	quiet := make([]byte, VADSampleRate*300/1000*2) // 300ms silence > 240ms pause

	// 1. Voice followed by 300ms silence -> triggers speculative ASR and Take() reuses it cleanly.
	et.Feed(ctx, voice)
	et.Feed(ctx, quiet)

	text, ok := et.Take(ctx)
	if !ok || text != "向下滚动" {
		t.Fatalf("expected speculative transcript hit, got ok=%v text=%q", ok, text)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 transcribe call, got %d", calls.Load())
	}

	// 2. Voice -> pause -> soft continuation word -> speculative transcript MUST be discarded!
	et.Feed(ctx, voice)
	et.Feed(ctx, quiet)
	// Soft word above room noise floor invalidates speculative snapshot.
	softTail := synthPCM16Tone(120, 0.025)
	et.Feed(ctx, softTail)

	if text2, ok2 := et.Take(ctx); ok2 || text2 != "" {
		t.Fatalf("expected speculative transcript discarded after continuation, got ok=%v text=%q", ok2, text2)
	}
}
