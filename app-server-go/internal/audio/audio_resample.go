package audio

import (
	"encoding/binary"
	"math"
)

// linearResampler maintains fractional phase continuity across consecutive audio buffers
// when downsampling arbitrary capture sample rates (e.g. 48kHz, 44.1kHz) to 16kHz mono.
type linearResampler struct {
	srcRate    int
	dstRate    int
	fracPos    float64
	lastSample float32
	hasLast    bool
}

func newLinearResampler(srcRate, dstRate int) *linearResampler {
	if srcRate <= 0 {
		srcRate = dstRate
	}
	return &linearResampler{
		srcRate: srcRate,
		dstRate: dstRate,
	}
}

// Process resamples mono [-1, 1] float32 samples into 16kHz little-endian 16-bit PCM bytes.
func (r *linearResampler) Process(mono []float32) []byte {
	if len(mono) == 0 {
		return nil
	}
	if r.srcRate == r.dstRate {
		r.lastSample = mono[len(mono)-1]
		r.hasLast = true
		return Float32ToPCM16(mono)
	}

	step := float64(r.srcRate) / float64(r.dstRate)
	estOut := int(float64(len(mono))/step) + 4
	out := make([]float32, 0, estOut)

	pos := r.fracPos
	n := float64(len(mono))
	for pos < n {
		idx := int(math.Floor(pos))
		frac := float32(pos - float64(idx))

		var s0, s1 float32
		if idx < 0 {
			if r.hasLast {
				s0 = r.lastSample
			}
			s1 = mono[0]
		} else {
			s0 = mono[idx]
			if idx+1 < len(mono) {
				s1 = mono[idx+1]
			} else {
				s1 = s0
			}
		}
		out = append(out, s0+(s1-s0)*frac)
		pos += step
	}
	r.fracPos = pos - n
	r.lastSample = mono[len(mono)-1]
	r.hasLast = true
	return Float32ToPCM16(out)
}

// decodeInterleavedToMonoFloat converts interleaved raw WASAPI/WAV samples (IEEE float32,
// PCM16, PCM24, PCM32, or PCM8) into mono [-1, 1] float32 samples.
func decodeInterleavedToMonoFloat(raw []byte, numFrames, channels, bitsPerSample int, isFloat, silent bool) []float32 {
	if numFrames <= 0 || channels <= 0 {
		return nil
	}
	mono := make([]float32, numFrames)
	if silent || len(raw) == 0 {
		return mono
	}

	bytesPerSample := bitsPerSample / 8
	if bytesPerSample <= 0 {
		return mono
	}
	frameBytes := channels * bytesPerSample
	availFrames := len(raw) / frameBytes
	if availFrames < numFrames {
		numFrames = availFrames
		mono = mono[:numFrames]
	}

	invCh := 1.0 / float32(channels)
	for f := 0; f < numFrames; f++ {
		base := f * frameBytes
		var acc float32
		for c := 0; c < channels; c++ {
			off := base + c*bytesPerSample
			var sample float32
			switch {
			case isFloat && bitsPerSample == 32:
				sample = math.Float32frombits(binary.LittleEndian.Uint32(raw[off : off+4]))
			case isFloat && bitsPerSample == 64:
				sample = float32(math.Float64frombits(binary.LittleEndian.Uint64(raw[off : off+8])))
			case !isFloat && bitsPerSample == 16:
				sample = float32(int16(binary.LittleEndian.Uint16(raw[off:off+2]))) / 32768.0
			case !isFloat && bitsPerSample == 24:
				v := int32(raw[off]) | int32(raw[off+1])<<8 | int32(raw[off+2])<<16
				if v&0x800000 != 0 {
					v |= ^0xffffff
				}
				sample = float32(v) / 8388608.0
			case !isFloat && bitsPerSample == 32:
				sample = float32(int32(binary.LittleEndian.Uint32(raw[off:off+4]))) / 2147483648.0
			case !isFloat && bitsPerSample == 8:
				sample = (float32(raw[off]) - 128.0) / 128.0
			}
			acc += sample
		}
		v := acc * invCh
		if v > 1.0 {
			v = 1.0
		} else if v < -1.0 {
			v = -1.0
		}
		mono[f] = v
	}
	return mono
}
