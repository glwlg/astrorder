//go:build !windows

package audio

import (
	"context"
	"errors"
)

var (
	ErrNoCaptureDevice        = errors.New("未检测到可用的音频输入设备")
	ErrNoRenderDevice         = errors.New("未检测到可用的系统音频播放设备（扬声器或耳机）")
	ErrSystemAudioUnsupported = errors.New("当前系统暂不支持系统声音回环采集（仅 Windows 支持）")
	ErrDeviceInvalidated      = errors.New("音频采集设备已失效或断开")
)

func isSystemAudioCaptureSupported() bool {
	return false
}

func startWASAPICapture(ctx context.Context, loopback bool, onPCM func(pcm16 []byte)) (<-chan error, error) {
	return nil, ErrSystemAudioUnsupported
}
