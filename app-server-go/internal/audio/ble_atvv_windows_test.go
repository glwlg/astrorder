//go:build windows

package audio

import (
	"context"
	"os"
	"testing"
	"time"
	"unsafe"
)

func TestWin32BthLEGattStructLayouts(t *testing.T) {
	if sz := unsafe.Sizeof(bthLEUUID{}); sz != 20 {
		t.Fatalf("bthLEUUID size = %d, want 20", sz)
	}
	if sz := unsafe.Sizeof(bthLEGattService{}); sz != 24 {
		t.Fatalf("bthLEGattService size = %d, want 24", sz)
	}
	if sz := unsafe.Sizeof(bthLEGattCharacteristic{}); sz != 36 {
		t.Fatalf("bthLEGattCharacteristic size = %d, want 36", sz)
	}
	if sz := unsafe.Sizeof(bthLEGattDescriptor{}); sz != 32 {
		t.Fatalf("bthLEGattDescriptor size = %d, want 32", sz)
	}
	if sz := unsafe.Sizeof(bthLEGattDescriptorValue{}); sz != 80 {
		t.Fatalf("bthLEGattDescriptorValue size = %d, want 80", sz)
	}
	if sz := unsafe.Sizeof(bthGattValueChangedEvent{}); sz != 24 {
		t.Fatalf("bthGattValueChangedEvent size = %d, want 24", sz)
	}
}

func TestLiveXiaomiRemoteATVVHandshakeIfEnabled(t *testing.T) {
	if os.Getenv("ASTRORDER_LIVE_BLE_TEST") != "1" {
		t.Skip("set ASTRORDER_LIVE_BLE_TEST=1 to run live Xiaomi remote BLE handshake test")
	}
	devs, err := DiscoverATVVDevices()
	if err != nil {
		t.Fatalf("DiscoverATVVDevices: %v", err)
	}
	if len(devs) == 0 {
		t.Fatal("no paired ATVV BLE remote found")
	}
	t.Logf("Discovered %d ATVV device(s): %+v", len(devs), devs)

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	conn, err := OpenATVVDevice(ctx, devs[0])
	if err != nil {
		t.Fatalf("OpenATVVDevice: %v", err)
	}
	defer conn.Close()

	caps := conn.Caps()
	t.Logf("ATVV CAPS: ver=%s codecs=0x%04x model=%d frame=%d char=%d raw=[%s]",
		caps.VersionString(), caps.CodecsSupported, caps.InteractionModel,
		caps.BytesPerFrame, caps.BytesPerChar, caps.RawHex)
	if caps.MajorVersion == 0 && caps.MinorVersion == 0 {
		t.Fatalf("unexpected empty ATVV version: %+v", caps)
	}
}
