package audio

import (
	"encoding/binary"
	"fmt"
)

// Android TV Voice (ATVV) over BLE GATT protocol opcodes (v0.4 & v1.0).
// Service UUID: AB5E0001-5A21-4F05-BC7D-AF01F617B664
//   TX  (Host -> Remote): AB5E0002-5A21-4F05-BC7D-AF01F617B664
//   RX  (Remote -> Host): AB5E0003-5A21-4F05-BC7D-AF01F617B664 (ADPCM Audio)
//   CTL (Remote -> Host): AB5E0004-5A21-4F05-BC7D-AF01F617B664 (Control Notifications)
const (
	ATVVServiceUUIDStr = "ab5e0001-5a21-4f05-bc7d-af01f617b664"
	ATVVCharTXUUIDStr  = "ab5e0002-5a21-4f05-bc7d-af01f617b664"
	ATVVCharRXUUIDStr  = "ab5e0003-5a21-4f05-bc7d-af01f617b664"
	ATVVCharCTLUUIDStr = "ab5e0004-5a21-4f05-bc7d-af01f617b664"

	// Host -> Remote commands (written to ATVV_CHAR_TX)
	atvvCmdGetCaps  byte = 0x0A
	atvvCmdMicOpen  byte = 0x0C
	atvvCmdMicClose byte = 0x0D
	atvvCmdExtend   byte = 0x0E

	// Remote -> Host control notifications (received on ATVV_CHAR_CTL)
	atvvCtlAudioStop    byte = 0x00
	atvvCtlAudioStart   byte = 0x04
	atvvCtlStartSearch  byte = 0x08
	atvvCtlAudioSync    byte = 0x0A
	atvvCtlCapsResp     byte = 0x0B
	atvvCtlMicOpenError byte = 0x0C

	// Codec bitmasks in GET_CAPS / CAPS_RESP / MIC_OPEN
	atvvCodecADPCM8k  uint16 = 0x0001
	atvvCodecADPCM16k uint16 = 0x0002
	atvvCodecOpus     uint16 = 0x0004

	// Assistant interaction models (ATVV v1.0)
	atvvModelOnRequest byte = 0x00
	atvvModelPTT       byte = 0x01 // Press-to-Talk (click to start, remote/host stops)
	atvvModelHTT       byte = 0x03 // Hold-to-Talk (hold button while speaking, release stops)
)

// ATVVCaps holds negotiated capabilities from the remote's CAPS_RESP notification.
type ATVVCaps struct {
	MajorVersion     uint8
	MinorVersion     uint8
	CodecsSupported  uint16
	InteractionModel uint8
	BytesPerFrame    uint16
	BytesPerChar     uint16
	RawHex           string
}

func (c ATVVCaps) VersionString() string {
	return fmt.Sprintf("%d.%d", c.MajorVersion, c.MinorVersion)
}

func (c ATVVCaps) IsV1() bool {
	return c.MajorVersion >= 1
}

// PreferredSampleRate returns 16000 if 16kHz ADPCM is supported (or unknown), else 8000.
func (c ATVVCaps) PreferredSampleRate() int {
	if c.CodecsSupported == 0 || (c.CodecsSupported&atvvCodecADPCM16k) != 0 {
		return 16000
	}
	if (c.CodecsSupported & atvvCodecADPCM8k) != 0 {
		return 8000
	}
	return 16000
}

// PreferredCodecCode returns the ATVV codec selector (0x0002 = 16kHz ADPCM, 0x0001 = 8kHz ADPCM).
func (c ATVVCaps) PreferredCodecCode() uint16 {
	if c.PreferredSampleRate() == 8000 {
		return atvvCodecADPCM8k
	}
	return atvvCodecADPCM16k
}

// BuildATVVGetCaps builds a standard ATVV v1.0 (backward compatible with v0.4) GET_CAPS command.
func BuildATVVGetCaps(v1 bool) []byte {
	if v1 {
		// ATVV v1.0: [0x0A, major=0x01, minor=0x00, codecs_hi=0x00, codecs_lo=0x03 (8k|16k ADPCM), assistant_model=0x03 (HTT/PTT)]
		return []byte{atvvCmdGetCaps, 0x01, 0x00, 0x00, 0x03, 0x03}
	}
	// ATVV v0.4: [0x0A, major=0x00, minor=0x04, codecs_hi=0x00, codecs_lo=0x03]
	return []byte{atvvCmdGetCaps, 0x00, 0x04, 0x00, 0x03}
}

// BuildATVVMicOpen builds the MIC_OPEN command matching the remote's negotiated ATVV version.
func BuildATVVMicOpen(caps ATVVCaps) []byte {
	codec := caps.PreferredCodecCode()
	if caps.IsV1() {
		// ATVV v1.0 MIC_OPEN: [0x0C, audio_mode (0x00 = standard / ADPCM)]
		// Note: some v1.0 remotes (including Xiaomi) also accept [0x0C, 0x00] or [0x0C, hi, lo].
		// If CAPS_RESP reported codec flags in bytes 3..4 (v0.4 style) vs model byte (v1.0 style),
		// send [0x0C, 0x00] for pure v1.0 (when BytesPerFrame==0 or InteractionModel!=0), else big-endian codec.
		if caps.InteractionModel != 0 || caps.BytesPerFrame == 0 {
			return []byte{atvvCmdMicOpen, 0x00}
		}
	}
	return []byte{atvvCmdMicOpen, byte(codec >> 8), byte(codec & 0xFF)}
}

// BuildATVVMicClose builds the MIC_CLOSE command.
func BuildATVVMicClose(caps ATVVCaps, streamID byte) []byte {
	if caps.IsV1() && streamID != 0 {
		return []byte{atvvCmdMicClose, streamID}
	}
	return []byte{atvvCmdMicClose}
}

// ParseATVVCapsResp parses an ATVV CAPS_RESP (0x0B) control notification (both v0.4 and v1.0 layouts).
//
// ATVV v0.4 CAPS_RESP (9 bytes):
//   [0]=0x0B, [1]=major(0x00), [2]=minor(0x04), [3..4]=codecs_supported (BE),
//   [5..6]=bytes_per_frame (BE, e.g. 134), [7..8]=bytes_per_char (BE, e.g. 20)
//
// ATVV v1.0 CAPS_RESP (9 bytes):
//   [0]=0x0B, [1]=major(0x01), [2]=minor(0x00), [3]=codecs_supported (uint8),
//   [4]=assistant_interaction_model (0=OnReq, 1=PTT, 3=HTT),
//   [5..6]=bytes_per_frame (BE, e.g. 134 or 128), [7..8]=bytes_per_char (BE, e.g. 20)
func ParseATVVCapsResp(pkt []byte) (ATVVCaps, bool) {
	if len(pkt) < 3 || pkt[0] != atvvCtlCapsResp {
		return ATVVCaps{}, false
	}
	caps := ATVVCaps{
		MajorVersion: pkt[1],
		MinorVersion: pkt[2],
		RawHex:       fmt.Sprintf("% X", pkt),
	}
	if caps.MajorVersion >= 1 {
		// ATVV v1.0 layout
		if len(pkt) >= 4 {
			caps.CodecsSupported = uint16(pkt[3])
		}
		if len(pkt) >= 5 {
			caps.InteractionModel = pkt[4]
		}
		if len(pkt) >= 7 {
			caps.BytesPerFrame = binary.BigEndian.Uint16(pkt[5:7])
		}
		if len(pkt) >= 9 {
			caps.BytesPerChar = binary.BigEndian.Uint16(pkt[7:9])
		}
	} else {
		// ATVV v0.4 layout
		if len(pkt) >= 5 {
			caps.CodecsSupported = binary.BigEndian.Uint16(pkt[3:5])
		}
		if len(pkt) >= 7 {
			caps.BytesPerFrame = binary.BigEndian.Uint16(pkt[5:7])
		}
		if len(pkt) >= 9 {
			caps.BytesPerChar = binary.BigEndian.Uint16(pkt[7:9])
		}
	}
	if caps.BytesPerFrame == 0 {
		caps.BytesPerFrame = 134
	}
	if caps.BytesPerChar == 0 {
		caps.BytesPerChar = 20
	}
	return caps, true
}

// ParseATVVAudioStart parses an ATVV AUDIO_START (0x04) control notification.
func ParseATVVAudioStart(pkt []byte) (reason byte, codec byte, streamID byte, ok bool) {
	if len(pkt) < 1 || pkt[0] != atvvCtlAudioStart {
		return 0, 0, 0, false
	}
	if len(pkt) >= 2 {
		reason = pkt[1]
	}
	if len(pkt) >= 3 {
		codec = pkt[2]
	}
	if len(pkt) >= 4 {
		streamID = pkt[3]
	}
	return reason, codec, streamID, true
}

// ParseATVVAudioSync parses an ATVV AUDIO_SYNC (0x0A) control notification carrying IMA-ADPCM sync state.
func ParseATVVAudioSync(pkt []byte) (pred int16, stepIdx int, ok bool) {
	if len(pkt) < 4 || pkt[0] != atvvCtlAudioSync {
		return 0, 0, false
	}
	if len(pkt) >= 6 {
		// ATVV v1.0: [0x0A, frame_hi, frame_lo, pred_hi, pred_lo, step_idx]
		return int16(binary.BigEndian.Uint16(pkt[3:5])), int(pkt[5]), true
	}
	// Compact: [0x0A, pred_hi, pred_lo, step_idx]
	return int16(binary.BigEndian.Uint16(pkt[1:3])), int(pkt[3]), true
}

var imaIndexTable = [16]int{
	-1, -1, -1, -1, 2, 4, 6, 8,
	-1, -1, -1, -1, 2, 4, 6, 8,
}

var imaStepTable = [89]int{
	7, 8, 9, 10, 11, 12, 13, 14, 16, 17,
	19, 21, 23, 25, 28, 31, 34, 37, 41, 45,
	50, 55, 60, 66, 73, 80, 88, 97, 107, 118,
	130, 143, 157, 173, 190, 209, 230, 253, 279, 307,
	337, 371, 408, 449, 494, 544, 598, 658, 724, 796,
	876, 963, 1060, 1166, 1282, 1411, 1552, 1707, 1878, 2066,
	2272, 2499, 2749, 3024, 3327, 3660, 4026, 4428, 4871, 5358,
	5894, 6484, 7132, 7845, 8630, 9493, 10442, 11487, 12635, 13899,
	15289, 16818, 18500, 20350, 22385, 24623, 27086, 29794, 32767,
}

// ATVVAudioDecoder reassembles BLE notification chunks into ATVV ADPCM frames and
// decodes them into 16kHz mono 16-bit signed little-endian PCM suitable for R2T2 ASR.
type ATVVAudioDecoder struct {
	frameSize  int // expected bytes per ADPCM frame (typically 134 = 6B header + 128B data, or 128B headerless)
	headerSize int // 6 (standard ATVV), 3 (DVI header), or 0 (headerless)
	sampleRate int // 16000 or 8000

	buf       []byte
	predictor int
	stepIndex int
	resampler *linearResampler
}

func NewATVVAudioDecoder(caps ATVVCaps) *ATVVAudioDecoder {
	frameSz := int(caps.BytesPerFrame)
	if frameSz <= 0 {
		frameSz = 134
	}
	headerSz := 6
	switch {
	case frameSz == 120 || frameSz == 128 || frameSz == 20 || frameSz == 64:
		headerSz = 0
	case frameSz == 131:
		headerSz = 3
	case frameSz == 132:
		headerSz = 4
	case frameSz >= 134:
		headerSz = 6
	default:
		headerSz = 0
	}
	sr := caps.PreferredSampleRate()
	var rs *linearResampler
	if sr != VADSampleRate {
		rs = newLinearResampler(sr, VADSampleRate)
	}
	return &ATVVAudioDecoder{
		frameSize:  frameSz,
		headerSize: headerSz,
		sampleRate: sr,
		buf:        make([]byte, 0, frameSz*2),
		resampler:  rs,
	}
}

// Reset clears decoder state at the beginning of a new voice press.
func (d *ATVVAudioDecoder) Reset() {
	d.buf = d.buf[:0]
	d.predictor = 0
	d.stepIndex = 0
	if d.sampleRate != VADSampleRate {
		d.resampler = newLinearResampler(d.sampleRate, VADSampleRate)
	}
}

// SyncState updates the IMA-ADPCM predictor and step index from an ATVV AUDIO_SYNC (0x0A) control frame.
func (d *ATVVAudioDecoder) SyncState(predictor int16, stepIndex int) {
	d.predictor = int(predictor)
	if stepIndex < 0 {
		stepIndex = 0
	} else if stepIndex > 88 {
		stepIndex = 88
	}
	d.stepIndex = stepIndex
}

// PushNotification feeds one raw BLE notification payload from ATVV_CHAR_RX and returns
// any newly decoded 16kHz mono PCM16 bytes.
func (d *ATVVAudioDecoder) PushNotification(pkt []byte) []byte {
	if len(pkt) == 0 {
		return nil
	}
	if d.headerSize == 0 {
		// Headerless continuous ADPCM stream: decode immediately per notification for minimum latency.
		return d.decodeADPCMBytes(pkt)
	}

	d.buf = append(d.buf, pkt...)
	var out []byte
	for len(d.buf) >= d.frameSize {
		frame := d.buf[:d.frameSize]
		out = append(out, d.decodeHeaderedFrame(frame)...)
		d.buf = d.buf[d.frameSize:]
	}
	return out
}

// Flush decodes any partial tail buffered at AUDIO_STOP.
func (d *ATVVAudioDecoder) Flush() []byte {
	if len(d.buf) <= d.headerSize {
		d.buf = d.buf[:0]
		return nil
	}
	out := d.decodeHeaderedFrame(d.buf)
	d.buf = d.buf[:0]
	return out
}

func (d *ATVVAudioDecoder) decodeHeaderedFrame(frame []byte) []byte {
	switch d.headerSize {
	case 6:
		// Standard ATVV 6-byte header: [seq_hi, seq_lo, id, prev_pred_hi, prev_pred_lo, step_idx]
		pred := int16(binary.BigEndian.Uint16(frame[3:5]))
		stepIdx := int(frame[5])
		d.SyncState(pred, stepIdx)
		return d.decodeADPCMBytes(frame[6:])
	case 4:
		// 4-byte header: [prev_pred_hi, prev_pred_lo, step_idx, reserved]
		pred := int16(binary.BigEndian.Uint16(frame[0:2]))
		stepIdx := int(frame[2])
		d.SyncState(pred, stepIdx)
		return d.decodeADPCMBytes(frame[4:])
	case 3:
		// 3-byte DVI header: [prev_pred_hi, prev_pred_lo, step_idx]
		pred := int16(binary.BigEndian.Uint16(frame[0:2]))
		stepIdx := int(frame[2])
		d.SyncState(pred, stepIdx)
		return d.decodeADPCMBytes(frame[3:])
	default:
		return d.decodeADPCMBytes(frame)
	}
}

func (d *ATVVAudioDecoder) decodeADPCMBytes(data []byte) []byte {
	if len(data) == 0 {
		return nil
	}
	numSamples := len(data) * 2
	if d.resampler != nil {
		floats := make([]float32, numSamples)
		for i, b := range data {
			// ATVV packs high nibble first, then low nibble.
			s0 := d.decodeNibble((b >> 4) & 0x0F)
			s1 := d.decodeNibble(b & 0x0F)
			floats[i*2] = float32(s0) / 32768.0
			floats[i*2+1] = float32(s1) / 32768.0
		}
		return d.resampler.Process(floats)
	}

	pcm := make([]byte, numSamples*2)
	for i, b := range data {
		s0 := d.decodeNibble((b >> 4) & 0x0F)
		s1 := d.decodeNibble(b & 0x0F)
		binary.LittleEndian.PutUint16(pcm[i*4:i*4+2], uint16(s0))
		binary.LittleEndian.PutUint16(pcm[i*4+2:i*4+4], uint16(s1))
	}
	return pcm
}

func (d *ATVVAudioDecoder) decodeNibble(nibble byte) int16 {
	step := imaStepTable[d.stepIndex]
	diff := step >> 3
	if nibble&4 != 0 {
		diff += step
	}
	if nibble&2 != 0 {
		diff += step >> 1
	}
	if nibble&1 != 0 {
		diff += step >> 2
	}
	if nibble&8 != 0 {
		d.predictor -= diff
	} else {
		d.predictor += diff
	}
	if d.predictor > 32767 {
		d.predictor = 32767
	} else if d.predictor < -32768 {
		d.predictor = -32768
	}
	d.stepIndex += imaIndexTable[nibble&0x0F]
	if d.stepIndex < 0 {
		d.stepIndex = 0
	} else if d.stepIndex > 88 {
		d.stepIndex = 88
	}
	return int16(d.predictor)
}
