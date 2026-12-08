package audio

import (
	"encoding/binary"
	"testing"
)

func TestParseATVVCapsRespV04AndV10(t *testing.T) {
	// v0.4: 0x0B, 0x00, 0x04, codecs=0x0003, frame=134, char=20
	v04 := []byte{0x0B, 0x00, 0x04, 0x00, 0x03, 0x00, 0x86, 0x00, 0x14}
	caps, ok := ParseATVVCapsResp(v04)
	if !ok {
		t.Fatal("expected valid v0.4 caps")
	}
	if caps.VersionString() != "0.4" || caps.BytesPerFrame != 134 || caps.PreferredSampleRate() != 16000 {
		t.Fatalf("unexpected v0.4 caps: %+v", caps)
	}

	// v1.0: 0x0B, 0x01, 0x00, codecs=0x03, model=0x03 (HTT), frame=134, char=20
	v10 := []byte{0x0B, 0x01, 0x00, 0x03, 0x03, 0x00, 0x86, 0x00, 0x14}
	caps10, ok := ParseATVVCapsResp(v10)
	if !ok {
		t.Fatal("expected valid v1.0 caps")
	}
	if caps10.VersionString() != "1.0" || caps10.InteractionModel != atvvModelHTT || caps10.BytesPerFrame != 134 {
		t.Fatalf("unexpected v1.0 caps: %+v", caps10)
	}
}

func TestATVVAudioDecoderReassemblyAndADPCM(t *testing.T) {
	dec := NewATVVAudioDecoder(ATVVCaps{
		MajorVersion:    1,
		MinorVersion:    0,
		CodecsSupported: atvvCodecADPCM16k,
		BytesPerFrame:   134,
		BytesPerChar:    20,
	})

	// Build one 134-byte ATVV ADPCM frame: 6B header + 128B ADPCM payload
	frame := make([]byte, 134)
	binary.BigEndian.PutUint16(frame[0:2], 1)     // seq = 1
	frame[2] = 0                                   // id = 0
	binary.BigEndian.PutUint16(frame[3:5], 0x0400) // prev_pred = +1024
	frame[5] = 20                                  // step_index = 20
	for i := 6; i < 134; i++ {
		frame[i] = 0x2A // alternating positive/negative deltas
	}

	// Feed in realistic 20-byte BLE chunks (6x20 + 14 = 134)
	var decoded []byte
	for off := 0; off < len(frame); off += 20 {
		end := off + 20
		if end > len(frame) {
			end = len(frame)
		}
		decoded = append(decoded, dec.PushNotification(frame[off:end])...)
	}

	// 128 bytes ADPCM -> 256 samples -> 512 bytes PCM16
	if len(decoded) != 512 {
		t.Fatalf("expected 512 PCM16 bytes from 134-byte frame, got %d", len(decoded))
	}
	if rms := ComputePCM16RMS(decoded); rms <= 0.01 {
		t.Fatalf("expected non-silent decoded ADPCM audio, rms=%.5f", rms)
	}
}

func TestATVVAudioDecoder8kUpsample(t *testing.T) {
	dec := NewATVVAudioDecoder(ATVVCaps{
		MajorVersion:    0,
		MinorVersion:    4,
		CodecsSupported: atvvCodecADPCM8k,
		BytesPerFrame:   134,
	})
	frame := make([]byte, 134)
	frame[5] = 15
	for i := 6; i < 134; i++ {
		frame[i] = 0x3B
	}
	pcm := dec.PushNotification(frame)
	// 256 samples @ 8kHz -> ~512 samples @ 16kHz -> ~1024 bytes PCM16
	if len(pcm) < 980 || len(pcm) > 1060 {
		t.Fatalf("expected ~1024 bytes upsampled 16kHz PCM16, got %d", len(pcm))
	}
}
