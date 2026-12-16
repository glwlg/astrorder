//go:build windows

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modCombase                 = windows.NewLazySystemDLL("combase.dll")
	modNtdll                   = windows.NewLazySystemDLL("ntdll.dll")
	procRoInitialize           = modCombase.NewProc("RoInitialize")
	procRoUninitialize         = modCombase.NewProc("RoUninitialize")
	procRoGetActivationFactory = modCombase.NewProc("RoGetActivationFactory")
	procWindowsCreateString    = modCombase.NewProc("WindowsCreateString")
	procWindowsGetStringRawBuf = modCombase.NewProc("WindowsGetStringRawBuffer")
	procWindowsDeleteString    = modCombase.NewProc("WindowsDeleteString")
	procRtlMoveMemory          = modNtdll.NewProc("RtlMoveMemory")
)

const (
	roInitMultithreaded        = 1
	activationKindShareTarget  = 2
	asyncStatusStarted         = 0
	asyncStatusCompleted       = 1
	maxStreamReadBytes         = 40 << 20
	streamChunkSize            = 256 * 1024
)

var (
	iidIAppInstanceStatics          = windows.GUID{Data1: 0x9d11e77f, Data2: 0x9ea6, Data3: 0x47af, Data4: [8]byte{0xa6, 0xec, 0x46, 0x78, 0x4c, 0x5b, 0xa2, 0x54}}
	iidIShareTargetActivatedArgs    = windows.GUID{Data1: 0x4bdaf9c8, Data2: 0xcdb2, Data3: 0x4acb, Data4: [8]byte{0xbf, 0xc3, 0x66, 0x48, 0x56, 0x33, 0x78, 0xec}}
	iidIDataPackageView2            = windows.GUID{Data1: 0x40ecba95, Data2: 0x2450, Data3: 0x4c1d, Data4: [8]byte{0xb6, 0xb4, 0xed, 0x45, 0x46, 0x3d, 0xee, 0x9c}}
	iidIStandardDataFormatsStatics  = windows.GUID{Data1: 0x7ed681a1, Data2: 0xa880, Data3: 0x40c9, Data4: [8]byte{0xb4, 0xed, 0x0b, 0xee, 0x1e, 0x15, 0xf5, 0x49}}
	iidIStorageFile                 = windows.GUID{Data1: 0xfa3f6186, Data2: 0x4214, Data3: 0x428c, Data4: [8]byte{0xa6, 0x4c, 0x14, 0xc9, 0xac, 0x73, 0x15, 0xea}}
	iidIContentTypeProvider         = windows.GUID{Data1: 0x97d098a5, Data2: 0x3b99, Data3: 0x4de9, Data4: [8]byte{0x88, 0xa5, 0xe1, 0x1d, 0x2f, 0x50, 0xc7, 0x95}}
	iidIRandomAccessStream          = windows.GUID{Data1: 0x905a0fe1, Data2: 0xbc53, Data3: 0x11df, Data4: [8]byte{0x8c, 0x49, 0x00, 0x1e, 0x4f, 0xc6, 0x86, 0xda}}
	iidIBufferFactory               = windows.GUID{Data1: 0x71af914d, Data2: 0xc10f, Data3: 0x484b, Data4: [8]byte{0xbc, 0x50, 0x14, 0xbc, 0x62, 0x3b, 0x3a, 0x27}}
	iidIBufferByteAccess            = windows.GUID{Data1: 0x905a0fef, Data2: 0xbc53, Data3: 0x11df, Data4: [8]byte{0x8c, 0x49, 0x00, 0x1e, 0x4f, 0xc6, 0x86, 0xda}}
	iidIAsyncInfo                   = windows.GUID{Data1: 0x00000036, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIShareOperation2             = windows.GUID{Data1: 0x0ffb97c1, Data2: 0x9778, Data3: 0x4a09, Data4: [8]byte{0x8e, 0x5b, 0xcb, 0x5e, 0x48, 0x2d, 0x05, 0x55}}
)

type comObj struct {
	vtbl *[64]uintptr
}

func (o *comObj) call(slot int, args ...uintptr) uintptr {
	all := make([]uintptr, 0, len(args)+1)
	all = append(all, uintptr(unsafe.Pointer(o)))
	all = append(all, args...)
	r1, _, _ := syscall.SyscallN(o.vtbl[slot], all...)
	return r1
}

func (o *comObj) release() {
	if o != nil {
		o.call(2)
	}
}

func (o *comObj) queryInterface(iid *windows.GUID) (*comObj, error) {
	if o == nil {
		return nil, errors.New("nil COM object")
	}
	var out *comObj
	hr := o.call(0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 || out == nil {
		return nil, fmt.Errorf("QueryInterface failed: 0x%08x", uint32(hr))
	}
	return out, nil
}

func newHString(s string) (uintptr, error) {
	u16, err := windows.UTF16FromString(s)
	if err != nil {
		return 0, err
	}
	var length uint32
	if len(u16) > 0 {
		length = uint32(len(u16) - 1)
	}
	var hs uintptr
	var ptr *uint16
	if length > 0 {
		ptr = &u16[0]
	}
	hr, _, _ := procWindowsCreateString.Call(uintptr(unsafe.Pointer(ptr)), uintptr(length), uintptr(unsafe.Pointer(&hs)))
	if int32(hr) < 0 {
		return 0, fmt.Errorf("WindowsCreateString failed: 0x%08x", uint32(hr))
	}
	return hs, nil
}

func deleteHString(hs uintptr) {
	if hs != 0 {
		_, _, _ = procWindowsDeleteString.Call(hs)
	}
}

func hstringToString(hs uintptr) string {
	if hs == 0 {
		return ""
	}
	var length uint32
	bufPtr, _, _ := procWindowsGetStringRawBuf.Call(hs, uintptr(unsafe.Pointer(&length)))
	if bufPtr == 0 || length == 0 {
		return ""
	}
	u16 := make([]uint16, length)
	_, _, _ = procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&u16[0])), bufPtr, uintptr(length)*2)
	return windows.UTF16ToString(u16)
}

func getActivationFactory(className string, iid *windows.GUID) (*comObj, error) {
	hs, err := newHString(className)
	if err != nil {
		return nil, err
	}
	defer deleteHString(hs)
	var factory *comObj
	hr, _, _ := procRoGetActivationFactory.Call(hs, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&factory)))
	if int32(hr) < 0 || factory == nil {
		return nil, fmt.Errorf("RoGetActivationFactory(%s) failed: 0x%08x", className, uint32(hr))
	}
	return factory, nil
}

func waitAsync(op *comObj, timeout time.Duration) error {
	if op == nil {
		return errors.New("nil async op")
	}
	info, err := op.queryInterface(&iidIAsyncInfo)
	if err != nil {
		return err
	}
	defer info.release()

	deadline := time.Now().Add(timeout)
	for {
		var status int32
		hr := info.call(7, uintptr(unsafe.Pointer(&status)))
		if int32(hr) < 0 {
			return fmt.Errorf("IAsyncInfo.get_Status failed: 0x%08x", uint32(hr))
		}
		if status == asyncStatusCompleted {
			return nil
		}
		if status != asyncStatusStarted {
			var errCode int32
			_ = info.call(8, uintptr(unsafe.Pointer(&errCode)))
			return fmt.Errorf("async operation status=%d hresult=0x%08x", status, uint32(errCode))
		}
		if time.Now().After(deadline) {
			return errors.New("async operation timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func awaitHString(op *comObj) (string, error) {
	defer op.release()
	if err := waitAsync(op, 15*time.Second); err != nil {
		return "", err
	}
	var hs uintptr
	hr := op.call(8, uintptr(unsafe.Pointer(&hs)))
	if int32(hr) < 0 {
		return "", fmt.Errorf("GetResults(HSTRING) failed: 0x%08x", uint32(hr))
	}
	defer deleteHString(hs)
	return hstringToString(hs), nil
}

func awaitObject(op *comObj) (*comObj, error) {
	defer op.release()
	if err := waitAsync(op, 20*time.Second); err != nil {
		return nil, err
	}
	var out *comObj
	hr := op.call(8, uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 {
		return nil, fmt.Errorf("GetResults(object) failed: 0x%08x", uint32(hr))
	}
	return out, nil
}

func awaitProgressObject(op *comObj) (*comObj, error) {
	defer op.release()
	if err := waitAsync(op, 20*time.Second); err != nil {
		return nil, err
	}
	var out *comObj
	hr := op.call(10, uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 {
		return nil, fmt.Errorf("GetResults(progress) failed: 0x%08x", uint32(hr))
	}
	return out, nil
}

func readStandardFormat(statics *comObj, slot int, fallback string) string {
	if statics == nil {
		return fallback
	}
	var hs uintptr
	hr := statics.call(slot, uintptr(unsafe.Pointer(&hs)))
	if int32(hr) < 0 || hs == 0 {
		return fallback
	}
	defer deleteHString(hs)
	if v := hstringToString(hs); v != "" {
		return v
	}
	return fallback
}

func dataViewContains(view *comObj, formatID string) bool {
	if view == nil || formatID == "" {
		return false
	}
	hs, err := newHString(formatID)
	if err != nil {
		return false
	}
	defer deleteHString(hs)
	var ok byte
	hr := view.call(10, hs, uintptr(unsafe.Pointer(&ok)))
	return int32(hr) >= 0 && ok != 0
}

func readRandomAccessStream(stream *comObj) ([]byte, string, error) {
	if stream == nil {
		return nil, "", errors.New("nil stream")
	}
	contentType := ""
	if ctp, err := stream.queryInterface(&iidIContentTypeProvider); err == nil {
		var hs uintptr
		if int32(ctp.call(6, uintptr(unsafe.Pointer(&hs)))) >= 0 && hs != 0 {
			contentType = hstringToString(hs)
			deleteHString(hs)
		}
		ctp.release()
	}
	ras, err := stream.queryInterface(&iidIRandomAccessStream)
	if err != nil {
		return nil, contentType, err
	}
	defer ras.release()

	var totalSize uint64
	_ = ras.call(6, uintptr(unsafe.Pointer(&totalSize)))
	if totalSize > maxStreamReadBytes {
		return nil, contentType, fmt.Errorf("stream too large (%d bytes)", totalSize)
	}

	var inputStream *comObj
	hr := ras.call(8, 0, uintptr(unsafe.Pointer(&inputStream)))
	if int32(hr) < 0 || inputStream == nil {
		return nil, contentType, fmt.Errorf("GetInputStreamAt(0) failed: 0x%08x", uint32(hr))
	}
	defer inputStream.release()

	bufFactory, err := getActivationFactory("Windows.Storage.Streams.Buffer", &iidIBufferFactory)
	if err != nil {
		return nil, contentType, err
	}
	defer bufFactory.release()

	var out bytes.Buffer
	if totalSize > 0 && totalSize <= maxStreamReadBytes {
		out.Grow(int(totalSize))
	}

	for {
		var bufObj *comObj
		hr := bufFactory.call(6, uintptr(streamChunkSize), uintptr(unsafe.Pointer(&bufObj)))
		if int32(hr) < 0 || bufObj == nil {
			return nil, contentType, fmt.Errorf("Buffer.Create failed: 0x%08x", uint32(hr))
		}
		var readOp *comObj
		hr = inputStream.call(6, uintptr(unsafe.Pointer(bufObj)), uintptr(streamChunkSize), 0, uintptr(unsafe.Pointer(&readOp)))
		if int32(hr) < 0 || readOp == nil {
			bufObj.release()
			return nil, contentType, fmt.Errorf("IInputStream.ReadAsync failed: 0x%08x", uint32(hr))
		}
		resBuf, err := awaitProgressObject(readOp)
		bufObj.release()
		if err != nil {
			return nil, contentType, err
		}
		if resBuf == nil {
			break
		}
		var chunkLen uint32
		_ = resBuf.call(7, uintptr(unsafe.Pointer(&chunkLen)))
		if chunkLen == 0 {
			resBuf.release()
			break
		}
		byteAccess, err := resBuf.queryInterface(&iidIBufferByteAccess)
		if err != nil {
			resBuf.release()
			return nil, contentType, err
		}
		var rawPtr *byte
		hr = byteAccess.call(3, uintptr(unsafe.Pointer(&rawPtr)))
		if int32(hr) >= 0 && rawPtr != nil {
			chunk := unsafe.Slice(rawPtr, chunkLen)
			out.Write(chunk)
		}
		byteAccess.release()
		resBuf.release()

		if out.Len() > maxStreamReadBytes {
			return nil, contentType, errors.New("stream exceeded size limit")
		}
		if chunkLen < streamChunkSize {
			break
		}
	}
	return out.Bytes(), contentType, nil
}

func captureWindowsShareTarget(logger *log.Logger) (*capturedShare, bool, error) {
	hr, _, _ := procRoInitialize.Call(roInitMultithreaded)
	if int32(hr) < 0 && uint32(hr) != 0x80010106 { // RPC_E_CHANGED_MODE is fine
		return nil, false, fmt.Errorf("RoInitialize failed: 0x%08x", uint32(hr))
	}
	if int32(hr) >= 0 {
		defer procRoUninitialize.Call()
	}

	appInstanceFactory, err := getActivationFactory("Windows.ApplicationModel.AppInstance", &iidIAppInstanceStatics)
	if err != nil {
		return nil, false, err
	}
	defer appInstanceFactory.release()

	var activatedArgs *comObj
	hr = appInstanceFactory.call(7, uintptr(unsafe.Pointer(&activatedArgs)))
	if int32(hr) < 0 || activatedArgs == nil {
		logger.Printf("GetActivatedEventArgs returned empty/error hr=0x%08x", uint32(hr))
		return nil, false, nil
	}
	defer activatedArgs.release()

	var kind int32
	_ = activatedArgs.call(6, uintptr(unsafe.Pointer(&kind)))
	logger.Printf("ActivationKind=%d", kind)
	if kind != activationKindShareTarget {
		return nil, false, nil
	}

	shareArgs, err := activatedArgs.queryInterface(&iidIShareTargetActivatedArgs)
	if err != nil {
		return nil, true, err
	}
	defer shareArgs.release()

	var shareOp *comObj
	hr = shareArgs.call(6, uintptr(unsafe.Pointer(&shareOp)))
	if int32(hr) < 0 || shareOp == nil {
		return nil, true, fmt.Errorf("get_ShareOperation failed: 0x%08x", uint32(hr))
	}
	defer shareOp.release()

	// Notify Windows Share Broker that we started consuming the payload.
	_ = shareOp.call(9) // ReportStarted
	completed := false
	finishShare := func() {
		if completed {
			return
		}
		completed = true
		_ = shareOp.call(10) // ReportDataRetrieved
		_ = shareOp.call(13) // ReportCompleted
		if op2, err := shareOp.queryInterface(&iidIShareOperation2); err == nil {
			_ = op2.call(6) // DismissUI
			op2.release()
		}
	}
	defer finishShare()

	var dataView *comObj
	hr = shareOp.call(6, uintptr(unsafe.Pointer(&dataView)))
	if int32(hr) < 0 || dataView == nil {
		return nil, true, fmt.Errorf("get_Data failed: 0x%08x", uint32(hr))
	}
	defer dataView.release()

	result := &capturedShare{}

	// 1. Properties (Title, Description, ApplicationName)
	var props *comObj
	if int32(dataView.call(6, uintptr(unsafe.Pointer(&props)))) >= 0 && props != nil {
		var hs uintptr
		if int32(props.call(6, uintptr(unsafe.Pointer(&hs)))) >= 0 && hs != 0 {
			result.Title = hstringToString(hs)
			deleteHString(hs)
		}
		hs = 0
		if int32(props.call(7, uintptr(unsafe.Pointer(&hs)))) >= 0 && hs != 0 {
			result.Description = hstringToString(hs)
			deleteHString(hs)
		}
		hs = 0
		if int32(props.call(10, uintptr(unsafe.Pointer(&hs)))) >= 0 && hs != 0 {
			result.SourceApp = hstringToString(hs)
			deleteHString(hs)
		}
		props.release()
	}

	// 2. Available formats (super valuable for diagnostics & format detection)
	var fmtVec *comObj
	if int32(dataView.call(9, uintptr(unsafe.Pointer(&fmtVec)))) >= 0 && fmtVec != nil {
		var count uint32
		if int32(fmtVec.call(7, uintptr(unsafe.Pointer(&count)))) >= 0 {
			for i := uint32(0); i < count && i < 64; i++ {
				var hs uintptr
				if int32(fmtVec.call(6, uintptr(i), uintptr(unsafe.Pointer(&hs)))) >= 0 && hs != 0 {
					result.AvailableFormats = append(result.AvailableFormats, hstringToString(hs))
					deleteHString(hs)
				}
			}
		}
		fmtVec.release()
	}
	logger.Printf("Share props: app=%q title=%q formats=%v", result.SourceApp, result.Title, result.AvailableFormats)

	// 3. Standard format names
	stdFormats, _ := getActivationFactory("Windows.ApplicationModel.DataTransfer.StandardDataFormats", &iidIStandardDataFormatsStatics)
	if stdFormats != nil {
		defer stdFormats.release()
	}
	fmtText := readStandardFormat(stdFormats, 6, "Text")
	fmtURI := readStandardFormat(stdFormats, 7, "UniformResourceLocatorW")
	fmtHTML := readStandardFormat(stdFormats, 8, "HTML Format")
	fmtBitmap := readStandardFormat(stdFormats, 10, "Bitmap")
	fmtStorage := readStandardFormat(stdFormats, 11, "Shell IDList Array")

	// 4. Text
	if dataViewContains(dataView, fmtText) {
		var op *comObj
		if int32(dataView.call(12, uintptr(unsafe.Pointer(&op)))) >= 0 && op != nil {
			if txt, err := awaitHString(op); err == nil {
				result.Text = txt
			} else {
				logger.Printf("GetTextAsync err: %v", err)
			}
		}
	}

	// 5. WebLink / URI
	if dataView2, err := dataView.queryInterface(&iidIDataPackageView2); err == nil {
		if dataViewContains(dataView, "UniformResourceLocatorW") || dataViewContains(dataView, fmtURI) {
			var op *comObj
			if int32(dataView2.call(7, uintptr(unsafe.Pointer(&op)))) >= 0 && op != nil {
				if uriObj, err := awaitObject(op); err == nil && uriObj != nil {
					var hs uintptr
					if int32(uriObj.call(6, uintptr(unsafe.Pointer(&hs)))) >= 0 && hs != 0 {
						result.URL = hstringToString(hs)
						deleteHString(hs)
					}
					uriObj.release()
				}
			}
		}
		dataView2.release()
	}
	if result.URL == "" && dataViewContains(dataView, fmtURI) {
		var op *comObj
		if int32(dataView.call(14, uintptr(unsafe.Pointer(&op)))) >= 0 && op != nil {
			if uriObj, err := awaitObject(op); err == nil && uriObj != nil {
				var hs uintptr
				if int32(uriObj.call(6, uintptr(unsafe.Pointer(&hs)))) >= 0 && hs != 0 {
					result.URL = hstringToString(hs)
					deleteHString(hs)
				}
				uriObj.release()
			}
		}
	}

	// 6. HTML
	if dataViewContains(dataView, fmtHTML) {
		var op *comObj
		if int32(dataView.call(15, uintptr(unsafe.Pointer(&op)))) >= 0 && op != nil {
			if htmlText, err := awaitHString(op); err == nil {
				result.HTML = htmlText
			}
		}
	}

	// 7. StorageItems (files, images, WeChat bundled chat zips!)
	if dataViewContains(dataView, fmtStorage) {
		var op *comObj
		if int32(dataView.call(19, uintptr(unsafe.Pointer(&op)))) >= 0 && op != nil {
			if vec, err := awaitObject(op); err == nil && vec != nil {
				var count uint32
				if int32(vec.call(7, uintptr(unsafe.Pointer(&count)))) >= 0 {
					for i := uint32(0); i < count && i < 32; i++ {
						var item *comObj
						if int32(vec.call(6, uintptr(i), uintptr(unsafe.Pointer(&item)))) < 0 || item == nil {
							continue
						}
						var nameHS, pathHS uintptr
						_ = item.call(11, uintptr(unsafe.Pointer(&nameHS)))
						_ = item.call(12, uintptr(unsafe.Pointer(&pathHS)))
						name := hstringToString(nameHS)
						srcPath := hstringToString(pathHS)
						deleteHString(nameHS)
						deleteHString(pathHS)

						var fileBytes []byte
						var mediaType string
						if srcPath != "" {
							if data, rErr := readBoundedFile(srcPath, maxStreamReadBytes); rErr == nil && len(data) > 0 {
								fileBytes = data
							}
						}
						if len(fileBytes) == 0 {
							if sf, qErr := item.queryInterface(&iidIStorageFile); qErr == nil {
								var ctHS uintptr
								if int32(sf.call(7, uintptr(unsafe.Pointer(&ctHS)))) >= 0 && ctHS != 0 {
									mediaType = hstringToString(ctHS)
									deleteHString(ctHS)
								}
								var openOp *comObj
								if int32(sf.call(8, 0 /*FileAccessMode.Read*/, uintptr(unsafe.Pointer(&openOp)))) >= 0 && openOp != nil {
									if rasObj, aErr := awaitObject(openOp); aErr == nil && rasObj != nil {
										if data, ct, sErr := readRandomAccessStream(rasObj); sErr == nil && len(data) > 0 {
											fileBytes = data
											if mediaType == "" {
												mediaType = ct
											}
										} else if sErr != nil {
											logger.Printf("StorageFile stream read err for %q: %v", name, sErr)
										}
										rasObj.release()
									}
								}
								sf.release()
							}
						}
						item.release()

						if len(fileBytes) > 0 {
							if name == "" && srcPath != "" {
								name = filepath.Base(srcPath)
							}
							if name == "" {
								name = fmt.Sprintf("shared-%d.bin", i+1)
							}
							result.Files = append(result.Files, capturedFile{
								Name:       name,
								MediaType:  mediaType,
								SourcePath: srcPath,
								Data:       fileBytes,
							})
						}
					}
				}
				vec.release()
			} else if err != nil {
				logger.Printf("GetStorageItemsAsync err: %v", err)
			}
		}
	}

	// 8. Bitmap (only if no image file was already attached via StorageItems)
	if len(result.Files) == 0 && dataViewContains(dataView, fmtBitmap) {
		var op *comObj
		if int32(dataView.call(18, uintptr(unsafe.Pointer(&op)))) >= 0 && op != nil {
			if streamRef, err := awaitObject(op); err == nil && streamRef != nil {
				var openOp *comObj
				if int32(streamRef.call(6, uintptr(unsafe.Pointer(&openOp)))) >= 0 && openOp != nil {
					if stream, err := awaitObject(openOp); err == nil && stream != nil {
						if data, ct, sErr := readRandomAccessStream(stream); sErr == nil && len(data) > 0 {
							ext := ".png"
							if strings.Contains(strings.ToLower(ct), "jpeg") || strings.Contains(strings.ToLower(ct), "jpg") {
								ext = ".jpg"
							} else if strings.Contains(strings.ToLower(ct), "bmp") {
								ext = ".bmp"
							}
							result.Files = append(result.Files, capturedFile{
								Name:      "shared-image" + ext,
								MediaType: ct,
								Data:      data,
							})
						}
						stream.release()
					}
				}
				streamRef.release()
			}
		}
	}

	// Release WeChat / source app immediately once all bytes are in memory!
	finishShare()

	if result.SourceApp == "" {
		result.SourceApp = guessSourceApp(result)
	}
	return result, true, nil
}

func readBoundedFile(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() || info.Size() > maxBytes {
		return nil, fmt.Errorf("file skipped (dir=%v size=%d)", info.IsDir(), info.Size())
	}
	return io.ReadAll(io.LimitReader(f, maxBytes+1))
}

func guessSourceApp(share *capturedShare) string {
	for _, f := range share.Files {
		lower := strings.ToLower(f.SourcePath)
		if strings.Contains(lower, "xwechat_files") || strings.Contains(lower, "wechat files") || strings.Contains(lower, "weixin") {
			return "微信"
		}
	}
	return "系统共享"
}

func revealAstrorderWindow(desktopExe string, logger *log.Logger) {
	exe := strings.TrimSpace(desktopExe)
	if exe == "" {
		if self, err := os.Executable(); err == nil {
			for _, dir := range []string{filepath.Dir(self), filepath.Dir(filepath.Dir(self))} {
				candidate := filepath.Join(dir, "Astrorder.exe")
				if _, stErr := os.Stat(candidate); stErr == nil {
					exe = candidate
					break
				}
			}
		}
	}
	if exe == "" {
		logger.Printf("Astrorder.exe not found; skipping foreground reveal")
		return
	}
	cmdLine := fmt.Sprintf(`"%s" --packaged`, exe)
	cmdLinePtr, err := windows.UTF16PtrFromString(cmdLine)
	if err != nil {
		return
	}
	workDirPtr, _ := windows.UTF16PtrFromString(filepath.Dir(exe))
	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	const flags = windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP
	if err := windows.CreateProcess(nil, cmdLinePtr, nil, nil, false, flags, nil, workDirPtr, &si, &pi); err != nil {
		logger.Printf("CreateProcess(%s) failed: %v", exe, err)
		return
	}
	_ = windows.CloseHandle(pi.Thread)
	_ = windows.CloseHandle(pi.Process)
	logger.Printf("Signaled Astrorder.exe foreground reveal (pid=%d)", pi.ProcessId)
}
