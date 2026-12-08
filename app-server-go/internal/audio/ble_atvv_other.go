//go:build !windows

package audio

import (
	"context"
	"errors"
)

func isBLERemoteSupported() bool {
	return false
}

type ATVVDeviceInfo struct {
	DevicePath string `json:"device_path"`
	Name       string `json:"name"`
	MAC        string `json:"mac,omitempty"`
	VID        string `json:"vid,omitempty"`
	PID        string `json:"pid,omitempty"`
	Profile    string `json:"profile,omitempty"`
	Protocol   string `json:"protocol,omitempty"`
}

type ATVVEvent struct {
	IsAudio bool
	Handle  uint16
	Data    []byte
}

type ATVVConn interface {
	Device() ATVVDeviceInfo
	Caps() ATVVCaps
	WriteTX(payload []byte) error
	Events() <-chan ATVVEvent
	Close() error
}

func DiscoverATVVDevices() ([]ATVVDeviceInfo, error) {
	return nil, nil
}

func OpenATVVDevice(ctx context.Context, info ATVVDeviceInfo) (ATVVConn, error) {
	return nil, errors.New("当前系统暂不支持 Windows BLE GATT 语音遥控器对接")
}
