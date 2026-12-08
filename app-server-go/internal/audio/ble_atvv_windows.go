//go:build windows

package audio

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func isBLERemoteSupported() bool {
	return true
}

// Win32 SetupAPI & Bluetooth LE GATT DLL bindings (bluetoothapis.dll, setupapi.dll).
var (
	modSetupAPI                     = windows.NewLazySystemDLL("setupapi.dll")
	procSetupDiGetClassDevsW        = modSetupAPI.NewProc("SetupDiGetClassDevsW")
	procSetupDiEnumDeviceInterfaces = modSetupAPI.NewProc("SetupDiEnumDeviceInterfaces")
	procSetupDiGetDeviceInterfaceDetailW = modSetupAPI.NewProc("SetupDiGetDeviceInterfaceDetailW")
	procSetupDiDestroyDeviceInfoList = modSetupAPI.NewProc("SetupDiDestroyDeviceInfoList")

	modBluetoothAPIs                    = windows.NewLazySystemDLL("bluetoothapis.dll")
	procBluetoothGATTGetServices        = modBluetoothAPIs.NewProc("BluetoothGATTGetServices")
	procBluetoothGATTGetCharacteristics = modBluetoothAPIs.NewProc("BluetoothGATTGetCharacteristics")
	procBluetoothGATTGetDescriptors     = modBluetoothAPIs.NewProc("BluetoothGATTGetDescriptors")
	procBluetoothGATTSetDescriptorValue = modBluetoothAPIs.NewProc("BluetoothGATTSetDescriptorValue")
	procBluetoothGATTSetCharValue       = modBluetoothAPIs.NewProc("BluetoothGATTSetCharacteristicValue")
	procBluetoothGATTRegisterEvent      = modBluetoothAPIs.NewProc("BluetoothGATTRegisterEvent")
	procBluetoothGATTUnregisterEvent    = modBluetoothAPIs.NewProc("BluetoothGATTUnregisterEvent")
)

const (
	digcfPresent         = 0x00000002
	digcfDeviceInterface = 0x00000010

	bthGattFlagNone                 = 0x00000000
	bthGattFlagWriteWithoutResponse = 0x00000020
	bthGattEventCharValueChanged    = 0
	bthGattDescClientCharConfig     = 2 // ClientCharacteristicConfiguration
)

var (
	// GUID_BLUETOOTH_GATT_SERVICE_DEVICE_INTERFACE = {6e3bb679-4372-40c8-9eaa-4509df260cd8}
	guidBluetoothGattServiceInterface = windows.GUID{
		Data1: 0x6e3bb679, Data2: 0x4372, Data3: 0x40c8,
		Data4: [8]byte{0x9e, 0xaa, 0x45, 0x09, 0xdf, 0x26, 0x0c, 0xd8},
	}
	// ATVV Service UUID: AB5E0001-5A21-4F05-BC7D-AF01F617B664
	guidATVVService = windows.GUID{
		Data1: 0xab5e0001, Data2: 0x5a21, Data3: 0x4f05,
		Data4: [8]byte{0xbc, 0x7d, 0xaf, 0x01, 0xf6, 0x17, 0xb6, 0x64},
	}
	guidATVVCharTX = windows.GUID{
		Data1: 0xab5e0002, Data2: 0x5a21, Data3: 0x4f05,
		Data4: [8]byte{0xbc, 0x7d, 0xaf, 0x01, 0xf6, 0x17, 0xb6, 0x64},
	}
	guidATVVCharRX = windows.GUID{
		Data1: 0xab5e0003, Data2: 0x5a21, Data3: 0x4f05,
		Data4: [8]byte{0xbc, 0x7d, 0xaf, 0x01, 0xf6, 0x17, 0xb6, 0x64},
	}
	guidATVVCharCTL = windows.GUID{
		Data1: 0xab5e0004, Data2: 0x5a21, Data3: 0x4f05,
		Data4: [8]byte{0xbc, 0x7d, 0xaf, 0x01, 0xf6, 0x17, 0xb6, 0x64},
	}
)

// Exact MSVC x64 Win32 struct layouts matching Windows SDK 10.0.26100.0 bthledef.h.

type spDeviceInterfaceData struct {
	CbSize             uint32
	InterfaceClassGuid windows.GUID
	Flags              uint32
	Reserved           uintptr
}

type bthLEUUID struct {
	IsShortUuid uint8
	_           [3]byte
	LongUuid    windows.GUID // ShortUuid overlays first 2 bytes of LongUuid
}

func (u bthLEUUID) ShortUUID() uint16 {
	return uint16(u.LongUuid.Data1 & 0xFFFF)
}

type bthLEGattService struct {
	ServiceUuid     bthLEUUID
	AttributeHandle uint16
	_               [2]byte
}

type bthLEGattCharacteristic struct {
	ServiceHandle             uint16
	_                         [2]byte
	CharacteristicUuid        bthLEUUID
	AttributeHandle           uint16
	CharacteristicValueHandle uint16
	IsBroadcastable           uint8
	IsReadable                uint8
	IsWritable                uint8
	IsWritableWithoutResponse uint8
	IsSignedWritable          uint8
	IsNotifiable              uint8
	IsIndicatable             uint8
	HasExtendedProperties     uint8
}

type bthLEGattDescriptor struct {
	ServiceHandle        uint16
	CharacteristicHandle uint16
	DescriptorType       int32
	DescriptorUuid       bthLEUUID
	AttributeHandle      uint16
	_                    [2]byte
}

type bthLEGattDescriptorValue struct {
	DescriptorType int32
	DescriptorUuid bthLEUUID
	UnionData      [48]byte // ClientCharacteristicConfiguration: [0]=IsSubscribeToNotification, [1]=IsSubscribeToIndication
	DataSize       uint32
	Data           [1]byte
	_              [3]byte
}

type bthGattValueChangedEvent struct {
	ChangedAttributeHandle      uint16
	_                           [6]byte
	CharacteristicValueDataSize uintptr
	CharacteristicValue         uintptr // *BTH_LE_GATT_CHARACTERISTIC_VALUE
}

// ATVVDeviceInfo describes one discovered paired ATVV voice remote on Windows.
type ATVVDeviceInfo struct {
	DevicePath string `json:"device_path"`
	Name       string `json:"name"`
	MAC        string `json:"mac,omitempty"`
	VID        string `json:"vid,omitempty"`
	PID        string `json:"pid,omitempty"`
	Profile    string `json:"profile,omitempty"`
	Protocol   string `json:"protocol,omitempty"`
}

// DiscoverATVVDevices enumerates all present Windows BLE GATT service interfaces matching
// the Android TV Voice Service (AB5E0001-5A21-4F05-BC7D-AF01F617B664).
func DiscoverATVVDevices() ([]ATVVDeviceInfo, error) {
	var results []ATVVDeviceInfo
	seen := make(map[string]bool)

	for _, classGUID := range []windows.GUID{guidATVVService, guidBluetoothGattServiceInterface} {
		g := classGUID
		hDevInfo, _, err := procSetupDiGetClassDevsW.Call(
			uintptr(unsafe.Pointer(&g)),
			0,
			0,
			digcfPresent|digcfDeviceInterface,
		)
		if hDevInfo == 0 || hDevInfo == uintptr(windows.InvalidHandle) {
			_ = err
			continue
		}

		for idx := uint32(0); ; idx++ {
			var ifData spDeviceInterfaceData
			ifData.CbSize = uint32(unsafe.Sizeof(ifData))
			ok, _, _ := procSetupDiEnumDeviceInterfaces.Call(
				hDevInfo,
				0,
				uintptr(unsafe.Pointer(&g)),
				uintptr(idx),
				uintptr(unsafe.Pointer(&ifData)),
			)
			if ok == 0 {
				break
			}

			var reqSize uint32
			procSetupDiGetDeviceInterfaceDetailW.Call(
				hDevInfo,
				uintptr(unsafe.Pointer(&ifData)),
				0,
				0,
				uintptr(unsafe.Pointer(&reqSize)),
				0,
			)
			if reqSize < 8 {
				continue
			}
			buf := make([]byte, reqSize)
			// On 64-bit Windows, SP_DEVICE_INTERFACE_DETAIL_DATA_W.cbSize is 8 (4B uint32 + 2B WCHAR + 2B align).
			binary.LittleEndian.PutUint32(buf[0:4], 8)
			ok, _, _ = procSetupDiGetDeviceInterfaceDetailW.Call(
				hDevInfo,
				uintptr(unsafe.Pointer(&ifData)),
				uintptr(unsafe.Pointer(&buf[0])),
				uintptr(reqSize),
				0,
				0,
			)
			if ok == 0 {
				continue
			}
			path := utf16BytesToString(buf[4:])
			lower := strings.ToLower(path)
			if !strings.Contains(lower, "ab5e0001") {
				continue
			}
			if seen[lower] {
				continue
			}
			info := parseATVVDeviceInfo(path)
			dedupKey := lower
			if info.MAC != "" {
				dedupKey = "mac:" + info.MAC
			}
			if seen[dedupKey] {
				continue
			}
			seen[lower] = true
			seen[dedupKey] = true
			results = append(results, info)
		}

		procSetupDiDestroyDeviceInfoList.Call(hDevInfo)
	}

	return results, nil
}

func utf16BytesToString(b []byte) string {
	n := len(b) / 2
	u16 := make([]uint16, 0, n)
	for i := 0; i < n; i++ {
		v := binary.LittleEndian.Uint16(b[i*2 : i*2+2])
		if v == 0 {
			break
		}
		u16 = append(u16, v)
	}
	return syscall.UTF16ToString(u16)
}

func parseATVVDeviceInfo(path string) ATVVDeviceInfo {
	info := ATVVDeviceInfo{
		DevicePath: path,
		Name:       "蓝牙语音遥控器 (ATVV)",
		Profile:    "generic-atvv",
		Protocol:   "atvv",
	}
	upper := strings.ToUpper(path)
	if vidIdx := strings.Index(upper, "VID&"); vidIdx >= 0 && vidIdx+10 <= len(upper) {
		vidToken := upper[vidIdx+4:]
		if sep := strings.IndexAny(vidToken, "_#\\"); sep > 0 {
			vidToken = vidToken[:sep]
		}
		if len(vidToken) >= 4 {
			info.VID = vidToken[len(vidToken)-4:]
		}
	}
	if pidIdx := strings.Index(upper, "PID&"); pidIdx >= 0 {
		pidToken := upper[pidIdx+4:]
		if sep := strings.IndexAny(pidToken, "_#\\"); sep > 0 {
			pidToken = pidToken[:sep]
		}
		info.PID = pidToken
	}
	switch info.VID {
	case "2717":
		info.Name = "小米蓝牙语音遥控器"
		info.Profile = "xiaomi-atvv"
	case "18D1":
		info.Name = "Google TV 语音遥控器"
		info.Profile = "generic-atvv"
	case "054C":
		info.Name = "Sony 蓝牙语音遥控器"
		info.Profile = "generic-atvv"
	}
	// Extract trailing 12-hex MAC address before '#{ab5e0001...'
	if revIdx := strings.Index(upper, "REV&"); revIdx >= 0 {
		rest := upper[revIdx+4:]
		if u := strings.Index(rest, "_"); u >= 0 && u+13 <= len(rest) {
			macHex := rest[u+1 : u+13]
			if isHex12(macHex) {
				info.MAC = fmt.Sprintf("%s:%s:%s:%s:%s:%s",
					macHex[0:2], macHex[2:4], macHex[4:6], macHex[6:8], macHex[8:10], macHex[10:12])
			}
		}
	}
	return info
}

func isHex12(s string) bool {
	if len(s) != 12 {
		return false
	}
	for i := 0; i < 12; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// ATVVEvent represents one notification received from a connected BLE ATVV voice remote.
type ATVVEvent struct {
	IsAudio bool
	Handle  uint16
	Data    []byte
}

// Global callback registry so syscall.NewCallback never leaks or triggers GC pointer movement issues.
var (
	atvvCBRegistryMu sync.RWMutex
	atvvCBRegistry   = make(map[uintptr]*winATVVConn)
	atvvNextCBKey    uintptr
	atvvCBOnce       sync.Once
	atvvCBAddr       uintptr
)

func ensureATVVCallback() uintptr {
	atvvCBOnce.Do(func() {
		atvvCBAddr = syscall.NewCallback(func(eventType uintptr, eventOutParam uintptr, ctxKey uintptr) uintptr {
			if eventType != bthGattEventCharValueChanged || eventOutParam == 0 {
				return 0
			}
			ev := (*bthGattValueChangedEvent)(unsafe.Pointer(eventOutParam))
			if ev.CharacteristicValue == 0 {
				return 0
			}
			dataSize := *(*uint32)(unsafe.Pointer(ev.CharacteristicValue))
			if dataSize == 0 || dataSize > 512 {
				return 0
			}
			src := unsafe.Slice((*byte)(unsafe.Pointer(ev.CharacteristicValue+4)), int(dataSize))
			cp := make([]byte, int(dataSize))
			copy(cp, src)

			atvvCBRegistryMu.RLock()
			conn := atvvCBRegistry[ctxKey]
			atvvCBRegistryMu.RUnlock()
			if conn != nil {
				conn.dispatchNotification(ev.ChangedAttributeHandle, cp)
			}
			return 0
		})
	})
	return atvvCBAddr
}

// ATVVConn abstracts a live BLE GATT connection to an ATVV remote.
type ATVVConn interface {
	Device() ATVVDeviceInfo
	Caps() ATVVCaps
	WriteTX(payload []byte) error
	Events() <-chan ATVVEvent
	Close() error
}

type winATVVConn struct {
	info         ATVVDeviceInfo
	handle       windows.Handle
	txChar       bthLEGattCharacteristic
	rxChar       bthLEGattCharacteristic
	ctlChar      bthLEGattCharacteristic
	regHandleCTL windows.Handle
	regHandleRX  windows.Handle
	cbKey        uintptr
	caps         ATVVCaps
	events       chan ATVVEvent

	mu     sync.Mutex
	closed bool
}

// OpenATVVDevice opens the Windows BLE GATT service interface for an ATVV remote,
// enables notifications on CTL (ab5e0004) and RX (ab5e0003), and completes the GET_CAPS handshake.
func OpenATVVDevice(ctx context.Context, info ATVVDeviceInfo) (ATVVConn, error) {
	pathPtr, err := syscall.UTF16PtrFromString(info.DevicePath)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(
		pathPtr,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return nil, fmt.Errorf("打开蓝牙遥控器 GATT 接口失败: %w", err)
	}

	cleanupHandle := true
	defer func() {
		if cleanupHandle {
			_ = windows.CloseHandle(h)
		}
	}()

	// Enumerate characteristics directly on the service handle (h is already the AB5E0001 service interface).
	var charCount uint16
	hr, _, _ := procBluetoothGATTGetCharacteristics.Call(
		uintptr(h),
		0,
		0,
		0,
		uintptr(unsafe.Pointer(&charCount)),
		bthGattFlagNone,
	)
	if charCount == 0 {
		return nil, fmt.Errorf("未找到 ATVV GATT 特征 (hr=0x%08x)", uint32(hr))
	}
	chars := make([]bthLEGattCharacteristic, charCount)
	hr, _, _ = procBluetoothGATTGetCharacteristics.Call(
		uintptr(h),
		0,
		uintptr(charCount),
		uintptr(unsafe.Pointer(&chars[0])),
		uintptr(unsafe.Pointer(&charCount)),
		bthGattFlagNone,
	)
	if isHRFailure(hr) {
		return nil, fmt.Errorf("读取 ATVV GATT 特征失败 (hr=0x%08x)", uint32(hr))
	}

	var txChar, rxChar, ctlChar bthLEGattCharacteristic
	var hasTX, hasRX, hasCTL bool
	for _, c := range chars[:charCount] {
		if c.CharacteristicUuid.IsShortUuid != 0 {
			continue
		}
		switch c.CharacteristicUuid.LongUuid {
		case guidATVVCharTX:
			txChar, hasTX = c, true
		case guidATVVCharRX:
			rxChar, hasRX = c, true
		case guidATVVCharCTL:
			ctlChar, hasCTL = c, true
		}
	}
	if !hasTX || !hasRX || !hasCTL {
		return nil, fmt.Errorf("ATVV 特征不完整 (tx=%v rx=%v ctl=%v)", hasTX, hasRX, hasCTL)
	}

	conn := &winATVVConn{
		info:    info,
		handle:  h,
		txChar:  txChar,
		rxChar:  rxChar,
		ctlChar: ctlChar,
		events:  make(chan ATVVEvent, 256),
		caps: ATVVCaps{
			MajorVersion:    0,
			MinorVersion:    4,
			CodecsSupported: atvvCodecADPCM16k | atvvCodecADPCM8k,
			BytesPerFrame:   134,
			BytesPerChar:    20,
		},
	}

	// Register callback in global registry before calling BluetoothGATTRegisterEvent.
	atvvCBRegistryMu.Lock()
	atvvNextCBKey++
	conn.cbKey = atvvNextCBKey
	atvvCBRegistry[conn.cbKey] = conn
	atvvCBRegistryMu.Unlock()

	regCleanup := func() {
		atvvCBRegistryMu.Lock()
		delete(atvvCBRegistry, conn.cbKey)
		atvvCBRegistryMu.Unlock()
	}

	// Register separate event callbacks for CTL and RX characteristics so each characteristic
	// has an unambiguous Win32 registration handle.
	type reg1 struct {
		NumCharacteristics uint16
		_                  [2]byte
		Characteristics    [1]bthLEGattCharacteristic
	}
	regCTLParam := reg1{NumCharacteristics: 1, Characteristics: [1]bthLEGattCharacteristic{ctlChar}}
	var regHandleCTL windows.Handle
	hr, _, _ = procBluetoothGATTRegisterEvent.Call(
		uintptr(h),
		bthGattEventCharValueChanged,
		uintptr(unsafe.Pointer(&regCTLParam)),
		ensureATVVCallback(),
		conn.cbKey,
		uintptr(unsafe.Pointer(&regHandleCTL)),
		bthGattFlagNone,
	)
	if isHRFailure(hr) {
		regCleanup()
		return nil, fmt.Errorf("注册 BLE GATT 控制通知回调失败 (hr=0x%08x)", uint32(hr))
	}
	conn.regHandleCTL = regHandleCTL

	regRXParam := reg1{NumCharacteristics: 1, Characteristics: [1]bthLEGattCharacteristic{rxChar}}
	var regHandleRX windows.Handle
	hr, _, _ = procBluetoothGATTRegisterEvent.Call(
		uintptr(h),
		bthGattEventCharValueChanged,
		uintptr(unsafe.Pointer(&regRXParam)),
		ensureATVVCallback(),
		conn.cbKey,
		uintptr(unsafe.Pointer(&regHandleRX)),
		bthGattFlagNone,
	)
	if isHRFailure(hr) {
		_ = conn.Close()
		cleanupHandle = false
		return nil, fmt.Errorf("注册 BLE GATT 音频通知回调失败 (hr=0x%08x)", uint32(hr))
	}
	conn.regHandleRX = regHandleRX

	// Subscribe CCCD Notify on CTL first.
	if err := enableGATTNotify(h, &ctlChar); err != nil {
		_ = conn.Close()
		cleanupHandle = false
		return nil, fmt.Errorf("订阅遥控器控制通道失败: %w", err)
	}
	if err := enableGATTNotify(h, &rxChar); err != nil {
		_ = conn.Close()
		cleanupHandle = false
		return nil, fmt.Errorf("订阅遥控器音频通道失败: %w", err)
	}

	cleanupHandle = false

	// Perform ATVV GET_CAPS handshake (try v1.0 first, wait up to 1.5s for CAPS_RESP).
	_ = conn.WriteTX(BuildATVVGetCaps(true))
	capsDeadline := time.NewTimer(1500 * time.Millisecond)
	defer capsDeadline.Stop()

	gotCaps := false
	for !gotCaps {
		select {
		case ev := <-conn.events:
			if !ev.IsAudio {
				if parsed, ok := ParseATVVCapsResp(ev.Data); ok {
					conn.caps = parsed
					gotCaps = true
				}
			}
		case <-capsDeadline.C:
			// Fallback: try v0.4 GET_CAPS once before proceeding with defaults.
			_ = conn.WriteTX(BuildATVVGetCaps(false))
			select {
			case ev := <-conn.events:
				if !ev.IsAudio {
					if parsed, ok := ParseATVVCapsResp(ev.Data); ok {
						conn.caps = parsed
					}
				}
			case <-time.After(800 * time.Millisecond):
			case <-ctx.Done():
				_ = conn.Close()
				return nil, ctx.Err()
			}
			gotCaps = true
		case <-ctx.Done():
			_ = conn.Close()
			return nil, ctx.Err()
		}
	}

	// Re-assert RX CCCD subscription after GET_CAPS handshake (some ATVV v1.0 remotes reset audio CCCD on GET_CAPS).
	_ = enableGATTNotify(h, &rxChar)

	return conn, nil
}

func enableGATTNotify(h windows.Handle, ch *bthLEGattCharacteristic) error {
	var descCount uint16
	procBluetoothGATTGetDescriptors.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(ch)),
		0,
		0,
		uintptr(unsafe.Pointer(&descCount)),
		bthGattFlagNone,
	)
	if descCount == 0 {
		return errors.New("未找到 CCCD 描述符")
	}
	descs := make([]bthLEGattDescriptor, descCount)
	hr, _, _ := procBluetoothGATTGetDescriptors.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(ch)),
		uintptr(descCount),
		uintptr(unsafe.Pointer(&descs[0])),
		uintptr(unsafe.Pointer(&descCount)),
		bthGattFlagNone,
	)
	if isHRFailure(hr) {
		return fmt.Errorf("读取 GATT 描述符失败 (hr=0x%08x)", uint32(hr))
	}

	for i := range descs[:descCount] {
		d := &descs[i]
		if d.DescriptorType == bthGattDescClientCharConfig || (d.DescriptorUuid.IsShortUuid != 0 && d.DescriptorUuid.ShortUUID() == 0x2902) {
			var val bthLEGattDescriptorValue
			val.DescriptorType = bthGattDescClientCharConfig
			val.DescriptorUuid = d.DescriptorUuid
			val.UnionData[0] = 1 // IsSubscribeToNotification = TRUE
			hr, _, _ := procBluetoothGATTSetDescriptorValue.Call(
				uintptr(h),
				uintptr(unsafe.Pointer(d)),
				uintptr(unsafe.Pointer(&val)),
				bthGattFlagNone,
			)
			if isHRFailure(hr) {
				return fmt.Errorf("写入 CCCD 订阅失败 (hr=0x%08x)", uint32(hr))
			}
			return nil
		}
	}
	return errors.New("特征不包含 CCCD 通知描述符")
}

func (c *winATVVConn) dispatchNotification(attrHandle uint16, data []byte) {
	isAudio := attrHandle == c.rxChar.AttributeHandle || attrHandle == c.rxChar.CharacteristicValueHandle
	ev := ATVVEvent{
		IsAudio: isAudio,
		Handle:  attrHandle,
		Data:    data,
	}
	select {
	case c.events <- ev:
	default:
		// Drop oldest only if consumer severely stalled
	}
}

func (c *winATVVConn) Device() ATVVDeviceInfo { return c.info }
func (c *winATVVConn) Caps() ATVVCaps         { return c.caps }
func (c *winATVVConn) Events() <-chan ATVVEvent {
	return c.events
}

func (c *winATVVConn) WriteTX(payload []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.handle == 0 {
		return errors.New("蓝牙遥控器连接已关闭")
	}
	if len(payload) == 0 {
		return nil
	}
	// Allocate BTH_LE_GATT_CHARACTERISTIC_VALUE: 4-byte ULONG DataSize + Data bytes.
	buf := make([]byte, 4+len(payload))
	binary.LittleEndian.PutUint32(buf[0:4], uint32(len(payload)))
	copy(buf[4:], payload)

	flags := uintptr(bthGattFlagNone)
	if c.txChar.IsWritableWithoutResponse != 0 {
		flags = bthGattFlagWriteWithoutResponse
	}
	hr, _, _ := procBluetoothGATTSetCharValue.Call(
		uintptr(c.handle),
		uintptr(unsafe.Pointer(&c.txChar)),
		uintptr(unsafe.Pointer(&buf[0])),
		0,
		flags,
	)
	if isHRFailure(hr) && flags == bthGattFlagWriteWithoutResponse {
		// Retry with regular Write if WriteWithoutResponse fails
		hr, _, _ = procBluetoothGATTSetCharValue.Call(
			uintptr(c.handle),
			uintptr(unsafe.Pointer(&c.txChar)),
			uintptr(unsafe.Pointer(&buf[0])),
			0,
			bthGattFlagNone,
		)
	}
	if isHRFailure(hr) {
		return fmt.Errorf("发送遥控器指令失败 (hr=0x%08x)", uint32(hr))
	}
	return nil
}

func (c *winATVVConn) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	regCTL := c.regHandleCTL
	c.regHandleCTL = 0
	regRX := c.regHandleRX
	c.regHandleRX = 0
	h := c.handle
	c.handle = 0
	key := c.cbKey
	c.mu.Unlock()

	atvvCBRegistryMu.Lock()
	delete(atvvCBRegistry, key)
	atvvCBRegistryMu.Unlock()

	if regCTL != 0 {
		procBluetoothGATTUnregisterEvent.Call(uintptr(regCTL), bthGattFlagNone)
	}
	if regRX != 0 {
		procBluetoothGATTUnregisterEvent.Call(uintptr(regRX), bthGattFlagNone)
	}
	if h != 0 {
		_ = windows.CloseHandle(h)
	}
	return nil
}
