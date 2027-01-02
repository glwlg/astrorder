//go:build windows

package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ErrNoCaptureDevice        = errors.New("未检测到可用的音频输入设备")
	ErrNoRenderDevice         = errors.New("未检测到可用的系统音频播放设备（扬声器或耳机）")
	ErrSystemAudioUnsupported = errors.New("当前系统不支持系统声音回环采集")
	ErrDeviceInvalidated      = errors.New("音频采集设备已失效或断开")
)

func isSystemAudioCaptureSupported() bool {
	return true
}

var (
	modOle32             = windows.NewLazySystemDLL("ole32.dll")
	procCoInitializeEx   = modOle32.NewProc("CoInitializeEx")
	procCoUninitialize   = modOle32.NewProc("CoUninitialize")
	procCoCreateInstance = modOle32.NewProc("CoCreateInstance")
	procCoTaskMemFree    = modOle32.NewProc("CoTaskMemFree")
)

const (
	coinitMultithreaded        = 0x0
	clsctxAll                  = 0x17
	eRender                    = 0
	eCapture                   = 1
	eConsole                   = 0
	eMultimedia                = 1
	eCommunications            = 2
	audclntShareModeShared     = 0
	audclntStreamFlagsLoopback = 0x00020000
	audclntBufferFlagsSilent   = 0x2
	waveFormatPCM              = 0x0001
	waveFormatIEEEFloat        = 0x0003
	waveFormatExtensible       = 0xFFFE
	hrElementNotFound         = 0x80070490
	hrChangedMode             = 0x80010106
	audclntEDeviceInvalidated = 0x88890004
	audclntEServiceNotRunning = 0x88890010
)

var (
	clsidMMDeviceEnumerator = windows.GUID{Data1: 0xBCDE0395, Data2: 0xE52F, Data3: 0x467C, Data4: [8]byte{0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E}}
	iidIMMDeviceEnumerator  = windows.GUID{Data1: 0xA95664D2, Data2: 0x9614, Data3: 0x4F35, Data4: [8]byte{0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6}}
	iidIAudioClient         = windows.GUID{Data1: 0x1CB9AD4C, Data2: 0xDBFA, Data3: 0x4C32, Data4: [8]byte{0xB1, 0x78, 0xC2, 0xF5, 0x68, 0xA7, 0x03, 0xB2}}
	iidIAudioCaptureClient  = windows.GUID{Data1: 0xC8ADBD64, Data2: 0xE71E, Data3: 0x48A0, Data4: [8]byte{0xA4, 0xDE, 0x18, 0x5C, 0x39, 0x5C, 0xD3, 0x17}}
	ksSubFormatIEEEFloat    = windows.GUID{Data1: 0x00000003, Data2: 0x0000, Data3: 0x0010, Data4: [8]byte{0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71}}
)

type parsedWaveFormat struct {
	FormatTag     uint16
	Channels      int
	SamplesPerSec int
	BlockAlign    int
	BitsPerSample int
	IsFloat       bool
}

// parseWaveFormatExBytes decodes a packed Windows WAVEFORMATEX / WAVEFORMATEXTENSIBLE
// buffer (#pragma pack(1) in mmreg.h: WAVEFORMATEX is 18 bytes, SubFormat GUID starts at byte 24).
func parseWaveFormatExBytes(buf []byte) (parsedWaveFormat, error) {
	if len(buf) < 18 {
		return parsedWaveFormat{}, fmt.Errorf("WAVEFORMATEX buffer too short: %d", len(buf))
	}
	formatTag := binary.LittleEndian.Uint16(buf[0:2])
	channels := int(binary.LittleEndian.Uint16(buf[2:4]))
	samplesPerSec := int(binary.LittleEndian.Uint32(buf[4:8]))
	blockAlign := int(binary.LittleEndian.Uint16(buf[12:14]))
	bits := int(binary.LittleEndian.Uint16(buf[14:16]))
	cbSize := int(binary.LittleEndian.Uint16(buf[16:18]))

	isFloat := formatTag == waveFormatIEEEFloat
	if formatTag == waveFormatExtensible && cbSize >= 22 && len(buf) >= 40 {
		var sub windows.GUID
		sub.Data1 = binary.LittleEndian.Uint32(buf[24:28])
		sub.Data2 = binary.LittleEndian.Uint16(buf[28:30])
		sub.Data3 = binary.LittleEndian.Uint16(buf[30:32])
		copy(sub.Data4[:], buf[32:40])
		isFloat = sub == ksSubFormatIEEEFloat
	}
	if blockAlign <= 0 && channels > 0 && bits > 0 {
		blockAlign = channels * (bits / 8)
	}
	return parsedWaveFormat{
		FormatTag:     formatTag,
		Channels:      channels,
		SamplesPerSec: samplesPerSec,
		BlockAlign:    blockAlign,
		BitsPerSample: bits,
		IsFloat:       isFloat,
	}, nil
}

func comVTableProc(obj uintptr, index uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	return *(*uintptr)(unsafe.Pointer(vtbl + index*unsafe.Sizeof(uintptr(0))))
}

func comRelease(obj uintptr) {
	if obj != 0 {
		syscall.SyscallN(comVTableProc(obj, 2), obj)
	}
}

func isHRFailure(hr uintptr) bool {
	return int32(hr) < 0
}

// startWASAPICapture opens either the default Windows playback device in loopback mode
// (loopback=true) or the default Windows microphone capture device (loopback=false),
// streaming 16kHz mono 16-bit PCM frames to onPCM until ctx is cancelled.
// It returns a startup error immediately if the device cannot be opened.
func startWASAPICapture(ctx context.Context, loopback bool, onPCM func(pcm16 []byte)) (<-chan error, error) {
	started := make(chan error, 1)
	done := make(chan error, 1)

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hr, _, _ := procCoInitializeEx.Call(0, coinitMultithreaded)
		needUninit := hr == 0 || hr == 1
		if isHRFailure(hr) && uint32(hr) != hrChangedMode {
			started <- fmt.Errorf("CoInitializeEx failed: 0x%08x", uint32(hr))
			close(done)
			return
		}
		if needUninit {
			defer procCoUninitialize.Call()
		}

		var enumerator uintptr
		hr, _, _ = procCoCreateInstance.Call(
			uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)),
			0,
			clsctxAll,
			uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)),
			uintptr(unsafe.Pointer(&enumerator)),
		)
		if isHRFailure(hr) || enumerator == 0 {
			started <- fmt.Errorf("create MMDeviceEnumerator failed: 0x%08x", uint32(hr))
			close(done)
			return
		}
		defer comRelease(enumerator)

		dataFlow := uintptr(eCapture)
		if loopback {
			dataFlow = uintptr(eRender)
		}
		var device uintptr
		var lastHR uintptr
		for _, role := range []uintptr{eConsole, eMultimedia, eCommunications} {
			hr, _, _ = syscall.SyscallN(
				comVTableProc(enumerator, 4), // GetDefaultAudioEndpoint
				enumerator,
				dataFlow,
				role,
				uintptr(unsafe.Pointer(&device)),
			)
			lastHR = hr
			if !isHRFailure(hr) && device != 0 {
				break
			}
			device = 0
		}
		if device == 0 {
			baseErr := ErrNoCaptureDevice
			if loopback {
				baseErr = ErrNoRenderDevice
			}
			if uint32(lastHR) == hrElementNotFound {
				started <- baseErr
			} else {
				started <- fmt.Errorf("%w (0x%08x)", baseErr, uint32(lastHR))
			}
			close(done)
			return
		}
		defer comRelease(device)

		var audioClient uintptr
		hr, _, _ = syscall.SyscallN(
			comVTableProc(device, 3), // IMMDevice::Activate
			device,
			uintptr(unsafe.Pointer(&iidIAudioClient)),
			clsctxAll,
			0,
			uintptr(unsafe.Pointer(&audioClient)),
		)
		if isHRFailure(hr) || audioClient == 0 {
			started <- fmt.Errorf("activate IAudioClient failed: 0x%08x", uint32(hr))
			close(done)
			return
		}
		defer comRelease(audioClient)

		var pwfx uintptr
		hr, _, _ = syscall.SyscallN(
			comVTableProc(audioClient, 8), // IAudioClient::GetMixFormat
			audioClient,
			uintptr(unsafe.Pointer(&pwfx)),
		)
		if isHRFailure(hr) || pwfx == 0 {
			started <- fmt.Errorf("IAudioClient::GetMixFormat failed: 0x%08x", uint32(hr))
			close(done)
			return
		}
		defer procCoTaskMemFree.Call(pwfx)

		hdr18 := unsafe.Slice((*byte)(unsafe.Pointer(pwfx)), 18)
		cbSize := int(binary.LittleEndian.Uint16(hdr18[16:18]))
		totalHdr := 18
		if cbSize > 0 {
			if cbSize > 64 {
				cbSize = 64
			}
			totalHdr = 18 + cbSize
		}
		rawHdr := unsafe.Slice((*byte)(unsafe.Pointer(pwfx)), totalHdr)
		wfx, parseErr := parseWaveFormatExBytes(rawHdr)
		if parseErr != nil {
			started <- fmt.Errorf("parse WAVEFORMATEX failed: %w", parseErr)
			close(done)
			return
		}
		isFloat := wfx.IsFloat
		log.Printf("[wasapi] capture init loopback=%v tag=0x%04x rate=%d ch=%d bits=%d float=%v",
			loopback, wfx.FormatTag, wfx.SamplesPerSec, wfx.Channels, wfx.BitsPerSample, wfx.IsFloat)

		streamFlags := uintptr(0)
		if loopback {
			streamFlags = audclntStreamFlagsLoopback
		}
		const hnsBufferDuration = uintptr(5_000_000) // 500ms
		hr, _, _ = syscall.SyscallN(
			comVTableProc(audioClient, 3), // IAudioClient::Initialize
			audioClient,
			audclntShareModeShared,
			streamFlags,
			hnsBufferDuration,
			0,
			pwfx,
			0,
		)
		if isHRFailure(hr) {
			started <- fmt.Errorf("IAudioClient::Initialize failed: 0x%08x", uint32(hr))
			close(done)
			return
		}

		var captureClient uintptr
		hr, _, _ = syscall.SyscallN(
			comVTableProc(audioClient, 14), // IAudioClient::GetService
			audioClient,
			uintptr(unsafe.Pointer(&iidIAudioCaptureClient)),
			uintptr(unsafe.Pointer(&captureClient)),
		)
		if isHRFailure(hr) || captureClient == 0 {
			started <- fmt.Errorf("IAudioClient::GetService(IAudioCaptureClient) failed: 0x%08x", uint32(hr))
			close(done)
			return
		}
		defer comRelease(captureClient)

		hr, _, _ = syscall.SyscallN(comVTableProc(audioClient, 10), audioClient) // Start
		if isHRFailure(hr) {
			started <- fmt.Errorf("IAudioClient::Start failed: 0x%08x", uint32(hr))
			close(done)
			return
		}
		defer func() {
			syscall.SyscallN(comVTableProc(audioClient, 11), audioClient) // Stop
			log.Printf("[wasapi] capture stopped loopback=%v", loopback)
		}()

		started <- nil

		resampler := newLinearResampler(wfx.SamplesPerSec, VADSampleRate)
		channels := wfx.Channels
		bits := wfx.BitsPerSample
		blockAlign := wfx.BlockAlign
		if blockAlign <= 0 {
			blockAlign = channels * (bits / 8)
		}

		// WASAPI loopback stops emitting packets when system audio is completely silent.
		// Synthesize 32ms silent PCM16 frames during idle loopback gaps so Silero VAD
		// receives trailing silence and finalizes completed utterances promptly.
		silentFrame := make([]byte, vadFrameSize*2)
		lastDataAt := time.Now()
		ticker := time.NewTicker(16 * time.Millisecond)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				done <- nil
				close(done)
				return
			case <-ticker.C:
			}

			gotPacket := false
			for {
				var packetFrames uint32
				hr, _, _ = syscall.SyscallN(
					comVTableProc(captureClient, 5), // GetNextPacketSize
					captureClient,
					uintptr(unsafe.Pointer(&packetFrames)),
				)
				if isHRFailure(hr) {
					code := uint32(hr)
					if code == audclntEDeviceInvalidated || code == audclntEServiceNotRunning {
						done <- fmt.Errorf("%w (WASAPI GetNextPacketSize 0x%08x)", ErrDeviceInvalidated, code)
					} else {
						done <- fmt.Errorf("WASAPI GetNextPacketSize failed: 0x%08x", code)
					}
					close(done)
					return
				}
				if packetFrames == 0 {
					break
				}

				var dataPtr uintptr
				var numFrames uint32
				var flags uint32
				var devPos uint64
				var qpcPos uint64
				hr, _, _ = syscall.SyscallN(
					comVTableProc(captureClient, 3), // GetBuffer
					captureClient,
					uintptr(unsafe.Pointer(&dataPtr)),
					uintptr(unsafe.Pointer(&numFrames)),
					uintptr(unsafe.Pointer(&flags)),
					uintptr(unsafe.Pointer(&devPos)),
					uintptr(unsafe.Pointer(&qpcPos)),
				)
				if isHRFailure(hr) {
					code := uint32(hr)
					if code == audclntEDeviceInvalidated || code == audclntEServiceNotRunning {
						done <- fmt.Errorf("%w (WASAPI GetBuffer 0x%08x)", ErrDeviceInvalidated, code)
					} else {
						done <- fmt.Errorf("WASAPI GetBuffer failed: 0x%08x", code)
					}
					close(done)
					return
				}

				silent := (flags & audclntBufferFlagsSilent) != 0
				var raw []byte
				if !silent && dataPtr != 0 && numFrames > 0 {
					byteCount := int(numFrames) * blockAlign
					raw = unsafe.Slice((*byte)(unsafe.Pointer(dataPtr)), byteCount)
				}
				mono := decodeInterleavedToMonoFloat(raw, int(numFrames), channels, bits, isFloat, silent)
				syscall.SyscallN(comVTableProc(captureClient, 4), captureClient, uintptr(numFrames)) // ReleaseBuffer

				if len(mono) > 0 {
					gotPacket = true
					lastDataAt = time.Now()
					if pcm16 := resampler.Process(mono); len(pcm16) > 0 {
						onPCM(pcm16)
					}
				}
			}

			if loopback && !gotPacket {
				elapsed := time.Since(lastDataAt)
				if elapsed >= 32*time.Millisecond {
					steps := int(elapsed / (32 * time.Millisecond))
					if steps > 4 {
						steps = 4
					}
					lastDataAt = lastDataAt.Add(time.Duration(steps) * 32 * time.Millisecond)
					for i := 0; i < steps; i++ {
						onPCM(silentFrame)
					}
				}
			}
		}
	}()

	if err := <-started; err != nil {
		return nil, err
	}
	return done, nil
}
