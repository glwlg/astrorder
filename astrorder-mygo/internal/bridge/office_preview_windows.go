//go:build windows

package bridge

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	previewHandlerShellExGUID = `{8895b1c6-b41f-4c1c-a562-0d564250836f}`

	hkeyClassesRoot = uintptr(0x80000000)
	keyRead         = 0x20019

	coinitApartmentThreaded = 0x2
	clsctxInprocServer      = 0x1
	clsctxLocalServer       = 0x4
	stgmRead                = 0x00000000

	wsPopup        = 0x80000000
	wsClipSiblings = 0x04000000
	wsClipChildren = 0x02000000
	wsExToolWindow = 0x00000080

	swHide   = 0
	swShowNA = 8

	swpNoSize     = 0x0001
	swpNoMove     = 0x0002
	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010

	wmEraseBkgnd = 0x0014
	wmSize       = 0x0005
	wmQuit       = 0x0012
	wmApp        = 0x8000
	wmWakeWorker = wmApp + 73

	rpcEChangedMode = 0x80010106
)

type winGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

type winRECT struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type winPOINT struct {
	X int32
	Y int32
}

type winMSG struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPOINT
}

type winWNDCLASSEXW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

var (
	// Standard Windows Shell Preview Handler COM IIDs.
	iidIPreviewHandler        = winGUID{0x8895b1c6, 0xb41f, 0x4c1c, [8]byte{0xa5, 0x62, 0x0d, 0x56, 0x42, 0x50, 0x83, 0x6f}}
	iidIPreviewHandlerVisuals = winGUID{0x196bf9a5, 0xb346, 0x4ef0, [8]byte{0xaa, 0x1e, 0x5d, 0xcd, 0xb7, 0x67, 0x68, 0xb1}}
	iidIInitializeWithFile    = winGUID{0xb7d14566, 0x0509, 0x4cce, [8]byte{0xa7, 0x1f, 0x0a, 0x55, 0x42, 0x33, 0xbd, 0x9b}}
	iidIInitializeWithStream  = winGUID{0xb824b49d, 0x22ac, 0x4161, [8]byte{0xac, 0x8a, 0x99, 0x16, 0xe8, 0xfa, 0x3f, 0x7f}}
	iidIInitializeWithItem    = winGUID{0x7f73be3f, 0xfb79, 0x493c, [8]byte{0xa6, 0xc7, 0x7e, 0xe1, 0x4e, 0x24, 0x58, 0x41}}
	iidIShellItem             = winGUID{0x43826d1e, 0xe718, 0x42ee, [8]byte{0xbc, 0x55, 0xa1, 0xe2, 0x61, 0xc3, 0x7b, 0xfe}}

	dllKernel32 = syscall.NewLazyDLL("kernel32.dll")
	dllUser32   = syscall.NewLazyDLL("user32.dll")
	dllGdi32    = syscall.NewLazyDLL("gdi32.dll")
	dllAdvapi32 = syscall.NewLazyDLL("advapi32.dll")
	dllOle32    = syscall.NewLazyDLL("ole32.dll")
	dllShlwapi  = syscall.NewLazyDLL("shlwapi.dll")
	dllShell32  = syscall.NewLazyDLL("shell32.dll")

	procGetModuleHandleW        = dllKernel32.NewProc("GetModuleHandleW")
	procGetCurrentThreadId      = dllKernel32.NewProc("GetCurrentThreadId")
	procRegisterClassExW        = dllUser32.NewProc("RegisterClassExW")
	procCreateWindowExW         = dllUser32.NewProc("CreateWindowExW")
	procDestroyWindow           = dllUser32.NewProc("DestroyWindow")
	procDefWindowProcW          = dllUser32.NewProc("DefWindowProcW")
	procShowWindow              = dllUser32.NewProc("ShowWindow")
	procSetWindowPos            = dllUser32.NewProc("SetWindowPos")
	procGetClientRect           = dllUser32.NewProc("GetClientRect")
	procClientToScreen          = dllUser32.NewProc("ClientToScreen")
	procGetDpiForWindow         = dllUser32.NewProc("GetDpiForWindow")
	procIsWindow                = dllUser32.NewProc("IsWindow")
	procIsWindowVisible         = dllUser32.NewProc("IsWindowVisible")
	procIsIconic                = dllUser32.NewProc("IsIconic")
	procGetMessageW             = dllUser32.NewProc("GetMessageW")
	procTranslateMessage        = dllUser32.NewProc("TranslateMessage")
	procDispatchMessageW        = dllUser32.NewProc("DispatchMessageW")
	procPostThreadMessageW      = dllUser32.NewProc("PostThreadMessageW")
	procFillRect                = dllUser32.NewProc("FillRect")
	procCreateSolidBrush        = dllGdi32.NewProc("CreateSolidBrush")
	procDeleteObject            = dllGdi32.NewProc("DeleteObject")
	procRegOpenKeyExW           = dllAdvapi32.NewProc("RegOpenKeyExW")
	procRegQueryValueExW        = dllAdvapi32.NewProc("RegQueryValueExW")
	procRegCloseKey             = dllAdvapi32.NewProc("RegCloseKey")
	procCoInitializeEx          = dllOle32.NewProc("CoInitializeEx")
	procCoUninitialize          = dllOle32.NewProc("CoUninitialize")
	procCLSIDFromString         = dllOle32.NewProc("CLSIDFromString")
	procCoCreateInstance        = dllOle32.NewProc("CoCreateInstance")
	procSHCreateMemStream       = dllShlwapi.NewProc("SHCreateMemStream")
	procSHCreateItemFromParsing = dllShell32.NewProc("SHCreateItemFromParsingName")

	handlerRegMu    sync.RWMutex
	handlerRegCache = map[string]previewHandlerInfo{}

	officeHostClassOnce sync.Once
	officeHostClassName *uint16

	officeHostInstMu sync.RWMutex
	officeHostByHWND = map[uintptr]*officePreviewPlatform{}
)

type previewHandlerInfo struct {
	clsid string
	name  string
	found bool
}

func probeWindowsWSLDistro() string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "wsl.exe", "-l", "-q")
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		return ""
	}
	var text string
	hasUTF16BOM := len(out) >= 2 && out[0] == 0xFF && out[1] == 0xFE
	hasNUL := bytes.IndexByte(out, 0) >= 0
	if hasUTF16BOM || (hasNUL && len(out) >= 2) {
		data := out
		if hasUTF16BOM {
			data = data[2:]
		}
		if len(data)%2 == 0 {
			u16 := make([]uint16, len(data)/2)
			for i := 0; i < len(u16); i++ {
				u16[i] = binary.LittleEndian.Uint16(data[i*2 : i*2+2])
			}
			text = string(utf16.Decode(u16))
		} else {
			text = string(bytes.ReplaceAll(data, []byte{0}, nil))
		}
	} else {
		text = string(bytes.TrimPrefix(out, []byte{0xEF, 0xBB, 0xBF}))
	}
	for _, line := range strings.Split(text, "\n") {
		clean := strings.TrimSpace(strings.Trim(line, "\r\x00\ufeff"))
		clean = strings.TrimSpace(strings.TrimPrefix(clean, "*"))
		if clean != "" {
			return clean
		}
	}
	return ""
}

func regReadDefaultString(root uintptr, subKey string) (string, bool) {
	subPtr, err := syscall.UTF16PtrFromString(subKey)
	if err != nil {
		return "", false
	}
	var hKey uintptr
	r, _, _ := procRegOpenKeyExW.Call(root, uintptr(unsafe.Pointer(subPtr)), 0, keyRead, uintptr(unsafe.Pointer(&hKey)))
	if r != 0 {
		return "", false
	}
	defer procRegCloseKey.Call(hKey)

	var valType uint32
	var bufLen uint32
	r, _, _ = procRegQueryValueExW.Call(hKey, 0, 0, uintptr(unsafe.Pointer(&valType)), 0, uintptr(unsafe.Pointer(&bufLen)))
	if r != 0 || bufLen == 0 || (valType != 1 && valType != 2) {
		return "", false
	}
	buf := make([]uint16, (bufLen+1)/2)
	r, _, _ = procRegQueryValueExW.Call(hKey, 0, 0, uintptr(unsafe.Pointer(&valType)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bufLen)))
	if r != 0 {
		return "", false
	}
	s := strings.TrimSpace(syscall.UTF16ToString(buf))
	return s, s != ""
}

func lookupPreviewHandlerInfo(filePath string) previewHandlerInfo {
	ext := normalizedFileExt(filePath)
	if ext == "" || !IsOfficePreviewExt(ext) {
		return previewHandlerInfo{}
	}
	handlerRegMu.RLock()
	if cached, ok := handlerRegCache[ext]; ok {
		handlerRegMu.RUnlock()
		return cached
	}
	handlerRegMu.RUnlock()

	var clsid string
	if v, ok := regReadDefaultString(hkeyClassesRoot, ext+`\ShellEx\`+previewHandlerShellExGUID); ok {
		clsid = v
	}
	if clsid == "" {
		if progID, ok := regReadDefaultString(hkeyClassesRoot, ext); ok && progID != "" {
			if v, ok2 := regReadDefaultString(hkeyClassesRoot, progID+`\ShellEx\`+previewHandlerShellExGUID); ok2 {
				clsid = v
			}
		}
	}
	if clsid == "" {
		if v, ok := regReadDefaultString(hkeyClassesRoot, `SystemFileAssociations\`+ext+`\ShellEx\`+previewHandlerShellExGUID); ok {
			clsid = v
		}
	}

	info := previewHandlerInfo{}
	if strings.HasPrefix(clsid, "{") && strings.HasSuffix(clsid, "}") {
		info.clsid = clsid
		info.found = true
		if name, ok := regReadDefaultString(hkeyClassesRoot, `CLSID\`+clsid); ok {
			info.name = name
		} else {
			info.name = "本机 Office 预览器"
		}
	}

	handlerRegMu.Lock()
	handlerRegCache[ext] = info
	handlerRegMu.Unlock()
	return info
}

// HasOfficePreviewHandler checks whether Windows has a registered Shell
// IPreviewHandler (e.g. Microsoft Excel/Word/PowerPoint previewer or WPS) for filePath.
func HasOfficePreviewHandler(filePath string) (string, bool) {
	info := lookupPreviewHandlerInfo(filePath)
	return info.name, info.found
}

// Supported reports whether native Windows Office IPreviewHandler embedding is available.
func (h *OfficePreviewHost) Supported() bool {
	if h == nil || !mygo.App.IsReady() {
		return false
	}
	h.mu.Lock()
	win := h.win
	h.mu.Unlock()
	return win != nil && !win.IsDestroyed() && win.NativeHandle() != 0
}

// SetWindow binds the host mygo.Window whose Win32 HWND owns the preview container.
func (h *OfficePreviewHost) SetWindow(win *mygo.Window) {
	if h == nil {
		return
	}
	h.mu.Lock()
	prev := h.win
	oldUnsubs := h.unsubs
	h.unsubs = nil
	h.win = win
	h.mu.Unlock()

	for _, u := range oldUnsubs {
		if u != nil {
			u()
		}
	}
	if prev != nil && prev != win {
		h.Release()
	}
	if win == nil {
		return
	}

	var unsubs []func()
	unsubs = append(unsubs, win.OnMove(func() { h.syncBoundsFromWindow() }))
	unsubs = append(unsubs, win.OnResize(func() { h.syncBoundsFromWindow() }))
	unsubs = append(unsubs, win.OnMinimize(func() { h.setWindowHidden(true) }))
	unsubs = append(unsubs, win.OnHide(func() { h.setWindowHidden(true) }))
	unsubs = append(unsubs, win.OnRestore(func() { h.setWindowHidden(false); h.syncBoundsFromWindow() }))
	unsubs = append(unsubs, win.OnShow(func() { h.setWindowHidden(false); h.syncBoundsFromWindow() }))
	unsubs = append(unsubs, win.OnClosed(func() { h.Close() }))

	h.mu.Lock()
	if h.win == win {
		h.unsubs = unsubs
	} else {
		h.mu.Unlock()
		for _, u := range unsubs {
			if u != nil {
				u()
			}
		}
		return
	}
	h.mu.Unlock()
}

// SetOverlayOccluded hides the native Win32 preview HWND while modal overlays
// (Quick HUD, Lightbox, Share Inbox, etc.) are open without unloading the document.
func (h *OfficePreviewHost) SetOverlayOccluded(occluded bool) {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.occluded == occluded {
		h.mu.Unlock()
		return
	}
	h.occluded = occluded
	p := h.platformImpl
	ready := h.ready
	h.mu.Unlock()
	if p != nil && ready {
		p.post(func() {
			p.applyVisibilityLocked(!occluded && !p.winHidden)
		})
	}
}

func (h *OfficePreviewHost) setWindowHidden(hidden bool) {
	if h == nil {
		return
	}
	h.mu.Lock()
	p := h.platformImpl
	occluded := h.occluded
	ready := h.ready
	h.mu.Unlock()
	if p != nil {
		p.post(func() {
			p.winHidden = hidden
			if ready {
				p.applyVisibilityLocked(!hidden && !occluded)
			}
		})
	}
}

func (h *OfficePreviewHost) syncBoundsFromWindow() {
	if h == nil {
		return
	}
	h.mu.Lock()
	win := h.win
	p := h.platformImpl
	b := h.lastBounds
	hasB := h.hasBounds
	occluded := h.occluded
	ready := h.ready
	h.mu.Unlock()
	if win == nil || win.IsDestroyed() || p == nil || !hasB || !ready {
		return
	}
	parentHWND := win.NativeHandle()
	if parentHWND == 0 {
		return
	}
	scrX, scrY, pxW, pxH, ok := computeScreenRect(parentHWND, b)
	if !ok {
		return
	}
	p.post(func() {
		p.repositionLocked(parentHWND, scrX, scrY, pxW, pxH, !occluded && !p.winHidden)
	})
}

// State returns a thread-safe snapshot of the native Office preview status.
func (h *OfficePreviewHost) State() OfficePreviewStageState {
	if h == nil {
		return OfficePreviewStageState{}
	}
	sup := h.Supported()
	h.mu.Lock()
	defer h.mu.Unlock()
	return OfficePreviewStageState{
		Supported:   sup,
		Loading:     h.loading,
		Ready:       h.ready,
		HandlerName: h.handlerName,
		ActivePath:  h.activePath,
		Error:       h.lastErr,
	}
}

// Render allocates the layout box for the native Office preview, tracks its
// DIP bounds, lazily initializes the Windows IPreviewHandler on the dedicated
// COM STA thread, and keeps the owned Win32 container HWND locked to the box.
func (h *OfficePreviewHost) Render(req OfficePreviewRequest) OfficePreviewStageState {
	c := ui.Current()
	if c == nil {
		return h.State()
	}
	var stageEl ui.Element
	box := ui.Box().
		Key("office-preview-native-stage").
		Ref(&stageEl).
		Style(style.Width(style.Fill), style.Height(style.Fill)).
		Draw(func(_ *ui.Painter, r ui.Rect) {
			h.syncDrawRect(r)
		})

	if h == nil || !h.Supported() {
		return OfficePreviewStageState{Supported: false}
	}

	h.mu.Lock()
	prevEl := h.stageEl
	h.stageEl = stageEl
	h.mu.Unlock()

	var b ui.Rect
	if prevEl.Valid() {
		b = prevEl.Bounds()
	}
	if b.W <= 0 || b.H <= 0 {
		b = box.Bounds()
	}

	reqKey := strings.TrimSpace(req.FilePath) + "|" + strings.TrimSpace(req.ConnectionID)
	info := lookupPreviewHandlerInfo(req.FilePath)
	if !info.found {
		h.Release()
		return OfficePreviewStageState{
			Supported: true,
			Error:     "本机未注册该文件类型的 Office 预览程序",
		}
	}

	h.mu.Lock()
	win := h.win
	needLoad := h.activeKey != reqKey && reqKey != "|"
	occluded := h.occluded
	ready := h.ready
	loading := h.loading
	lastErr := h.lastErr
	prevBounds := h.lastBounds
	hasPrev := h.hasBounds
	darkChanged := h.dark != req.Dark
	h.dark = req.Dark
	if b.W > 2 && b.H > 2 {
		h.lastBounds = b
		h.hasBounds = true
	}
	var gen uint64
	if needLoad {
		h.gen++
		gen = h.gen
		h.activeKey = reqKey
		h.activePath = req.FilePath
		h.handlerName = info.name
		h.loading = true
		h.ready = false
		h.lastErr = ""
		loading = true
		ready = false
		lastErr = ""
	}
	p := h.ensurePlatformLocked()
	h.mu.Unlock()

	if win == nil || win.IsDestroyed() {
		return h.State()
	}
	parentHWND := win.NativeHandle()
	if parentHWND == 0 {
		return h.State()
	}

	if needLoad {
		useBounds := b
		if useBounds.W <= 2 || useBounds.H <= 2 {
			useBounds = ui.Rect{X: 340, Y: 80, W: 640, H: 600}
		}
		go h.loadDocumentAsync(gen, parentHWND, win, p, info, req, useBounds)
	} else if ready && b.W > 2 && b.H > 2 && (!hasPrev || rectChanged(prevBounds, b) || darkChanged) {
		if scrX, scrY, pxW, pxH, ok := computeScreenRect(parentHWND, b); ok {
			bgColor := officePreviewBGRColor(req.Dark)
			p.post(func() {
				p.bgColor = bgColor
				p.repositionLocked(parentHWND, scrX, scrY, pxW, pxH, !occluded && !p.winHidden)
			})
		}
	}

	return OfficePreviewStageState{
		Supported:   true,
		Loading:     loading,
		Ready:       ready,
		HandlerName: info.name,
		ActivePath:  req.FilePath,
		Error:       lastErr,
	}
}

func (h *OfficePreviewHost) syncDrawRect(b ui.Rect) {
	if h == nil || b.W <= 2 || b.H <= 2 {
		return
	}
	h.mu.Lock()
	changed := !h.hasBounds || rectChanged(h.lastBounds, b)
	if changed {
		h.lastBounds = b
		h.hasBounds = true
	}
	win := h.win
	p := h.platformImpl
	ready := h.ready
	occluded := h.occluded
	dark := h.dark
	h.mu.Unlock()
	if !changed || !ready || win == nil || win.IsDestroyed() || p == nil {
		return
	}
	parentHWND := win.NativeHandle()
	if parentHWND == 0 {
		return
	}
	if scrX, scrY, pxW, pxH, ok := computeScreenRect(parentHWND, b); ok {
		bgColor := officePreviewBGRColor(dark)
		p.post(func() {
			p.bgColor = bgColor
			p.repositionLocked(parentHWND, scrX, scrY, pxW, pxH, !occluded && !p.winHidden)
		})
	}
}

func rectChanged(a, b ui.Rect) bool {
	return math.Abs(float64(a.X-b.X)) > 0.5 ||
		math.Abs(float64(a.Y-b.Y)) > 0.5 ||
		math.Abs(float64(a.W-b.W)) > 0.5 ||
		math.Abs(float64(a.H-b.H)) > 0.5
}

func officePreviewBGRColor(dark bool) uint32 {
	if dark {
		// #131416 in COLORREF (0x00BBGGRR)
		return 0x00161413
	}
	// #F5F4F0 in COLORREF (0x00BBGGRR)
	return 0x00F0F4F5
}

func computeScreenRect(parentHWND uintptr, b ui.Rect) (scrX, scrY, pxW, pxH int32, ok bool) {
	if parentHWND == 0 || b.W <= 2 || b.H <= 2 {
		return 0, 0, 0, 0, false
	}
	dpi := float64(96)
	if procGetDpiForWindow.Find() == nil {
		if d, _, _ := procGetDpiForWindow.Call(parentHWND); d >= 48 && d <= 480 {
			dpi = float64(d)
		}
	}
	scale := dpi / 96.0
	pt := winPOINT{
		X: int32(math.Round(float64(b.X) * scale)),
		Y: int32(math.Round(float64(b.Y) * scale)),
	}
	r, _, _ := procClientToScreen.Call(parentHWND, uintptr(unsafe.Pointer(&pt)))
	if r == 0 {
		return 0, 0, 0, 0, false
	}
	w := int32(math.Round(float64(b.W) * scale))
	h := int32(math.Round(float64(b.H) * scale))
	if w < 10 || h < 10 {
		return 0, 0, 0, 0, false
	}
	return pt.X, pt.Y, w, h, true
}

func (h *OfficePreviewHost) loadDocumentAsync(
	gen uint64,
	parentHWND uintptr,
	win *mygo.Window,
	p *officePreviewPlatform,
	info previewHandlerInfo,
	req OfficePreviewRequest,
	initialBounds ui.Rect,
) {
	// Resolve Windows path or stage remote/SSH bytes to a local temp file off the UI thread.
	winPath, isRemote := ResolveWindowsOpenPath(req.FilePath, req.ConnectionID, "")
	var fileBytes []byte
	if isRemote || winPath == "" {
		if req.FetchBytes == nil {
			h.finishLoadError(gen, win, "无法读取远端文件内容以供本机 Office 预览")
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		data, err := req.FetchBytes(ctx, req.FilePath, req.SessionID, req.ConnectionID)
		cancel()
		if err != nil {
			h.finishLoadError(gen, win, "下载文件失败: "+err.Error())
			return
		}
		staged, err := StageOfficePreviewTempFile(req.FilePath+"|"+req.ConnectionID, req.FilePath, data)
		if err != nil {
			h.finishLoadError(gen, win, "暂存临时文件失败: "+err.Error())
			return
		}
		winPath = staged
		fileBytes = data
	} else {
		// Pre-read local file bytes for non-locking IInitializeWithStream fallback (also detects unreadable UNC paths).
		if data, err := os.ReadFile(winPath); err == nil && len(data) > 0 {
			fileBytes = data
			// If path is a \\wsl.localhost\ UNC path, stage a fast local %TEMP% copy as well because
			// Microsoft Office Protected View sometimes blocks previewing UNC network paths directly.
			if strings.HasPrefix(winPath, `\\`) {
				if staged, stErr := StageOfficePreviewTempFile(winPath, req.FilePath, data); stErr == nil {
					winPath = staged
				}
			}
		} else if req.FetchBytes != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			data, fetchErr := req.FetchBytes(ctx, req.FilePath, req.SessionID, req.ConnectionID)
			cancel()
			if fetchErr == nil && len(data) > 0 {
				if staged, stErr := StageOfficePreviewTempFile(req.FilePath+"|"+req.ConnectionID, req.FilePath, data); stErr == nil {
					winPath = staged
					fileBytes = data
				}
			}
		}
	}

	h.mu.Lock()
	if h.gen != gen {
		h.mu.Unlock()
		return
	}
	curBounds := h.lastBounds
	if curBounds.W <= 2 || curBounds.H <= 2 {
		curBounds = initialBounds
	}
	occluded := h.occluded
	bgColor := officePreviewBGRColor(h.dark)
	h.mu.Unlock()

	scrX, scrY, pxW, pxH, ok := computeScreenRect(parentHWND, curBounds)
	if !ok {
		scrX, scrY, pxW, pxH = 200, 120, 640, 560
	}

	errCh := make(chan error, 1)
	p.post(func() {
		// Re-check generation inside STA before doing heavy COM instantiation.
		h.mu.Lock()
		stale := h.gen != gen
		h.mu.Unlock()
		if stale {
			errCh <- nil
			return
		}
		errCh <- p.mountPreviewLocked(parentHWND, info.clsid, winPath, fileBytes, scrX, scrY, pxW, pxH, bgColor, !occluded)
	})
	err := <-errCh

	h.mu.Lock()
	if h.gen != gen {
		h.mu.Unlock()
		return
	}
	h.loading = false
	if err != nil {
		h.ready = false
		h.lastErr = err.Error()
	} else {
		h.ready = true
		h.lastErr = ""
	}
	latestBounds := h.lastBounds
	latestOccluded := h.occluded
	h.mu.Unlock()

	// Sync to the latest layout bounds in case Sidecar moved/resized while Office was booting.
	if err == nil && latestBounds.W > 2 && latestBounds.H > 2 {
		if sx, sy, sw, sh, ok2 := computeScreenRect(parentHWND, latestBounds); ok2 {
			p.post(func() {
				p.repositionLocked(parentHWND, sx, sy, sw, sh, !latestOccluded && !p.winHidden)
			})
		}
	}
	h.notifyUI()
	if win != nil && !win.IsDestroyed() {
		win.Invalidate()
	}
}

func (h *OfficePreviewHost) finishLoadError(gen uint64, win *mygo.Window, msg string) {
	h.mu.Lock()
	if h.gen == gen {
		h.loading = false
		h.ready = false
		h.lastErr = msg
	}
	h.mu.Unlock()
	h.notifyUI()
	if win != nil && !win.IsDestroyed() {
		win.Invalidate()
	}
}

// Reload forces re-mounting the active Office preview document.
func (h *OfficePreviewHost) Reload() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.activeKey = ""
	win := h.win
	h.mu.Unlock()
	h.notifyUI()
	if win != nil && !win.IsDestroyed() {
		win.Invalidate()
	}
}

// Release immediately unloads the active COM IPreviewHandler and destroys its
// child container HWND so prevhost.exe / Excel previewer exits cleanly with zero idle RAM.
func (h *OfficePreviewHost) Release() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.gen++
	h.activeKey = ""
	h.activePath = ""
	h.loading = false
	h.ready = false
	h.lastErr = ""
	p := h.platformImpl
	h.mu.Unlock()

	if p != nil {
		done := make(chan struct{})
		p.post(func() {
			p.unloadLocked()
			close(done)
		})
		select {
		case <-done:
		case <-time.After(1500 * time.Millisecond):
		}
	}
}

// Close tears down the dedicated COM STA thread and unsubscribes all window listeners.
func (h *OfficePreviewHost) Close() {
	if h == nil {
		return
	}
	h.Release()
	h.mu.Lock()
	unsubs := h.unsubs
	h.unsubs = nil
	p := h.platformImpl
	h.platformImpl = nil
	h.mu.Unlock()

	for _, u := range unsubs {
		if u != nil {
			u()
		}
	}
	if p != nil {
		p.stop()
	}
}

func (h *OfficePreviewHost) ensurePlatformLocked() *officePreviewPlatform {
	if h.platformImpl == nil {
		h.platformImpl = newOfficePreviewPlatform()
	}
	return h.platformImpl
}

// --- Dedicated Windows COM STA Thread & Owned Host Container HWND ---

type officePreviewPlatform struct {
	mu      sync.Mutex
	tid     uint32
	closed  bool
	queue   []func()
	readyCh chan struct{}

	// Strictly accessed on the STA OS thread:
	hostHWND  uintptr
	ownerHWND uintptr
	ph        *comUnknown // IPreviewHandler
	stream    *comUnknown // IStream (kept alive while IPreviewHandler is loaded)
	bgColor   uint32
	winHidden bool
}

func newOfficePreviewPlatform() *officePreviewPlatform {
	p := &officePreviewPlatform{
		readyCh: make(chan struct{}),
		bgColor: officePreviewBGRColor(false),
	}
	go p.staLoop()
	<-p.readyCh
	return p
}

func (p *officePreviewPlatform) post(fn func()) {
	if p == nil || fn == nil {
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.queue = append(p.queue, fn)
	tid := p.tid
	p.mu.Unlock()
	if tid != 0 {
		procPostThreadMessageW.Call(uintptr(tid), wmWakeWorker, 0, 0)
	}
}

func (p *officePreviewPlatform) stop() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	tid := p.tid
	p.mu.Unlock()
	if tid != 0 {
		procPostThreadMessageW.Call(uintptr(tid), wmQuit, 0, 0)
	}
}

func (p *officePreviewPlatform) drainQueue() {
	for {
		p.mu.Lock()
		if len(p.queue) == 0 {
			p.mu.Unlock()
			return
		}
		batch := p.queue
		p.queue = nil
		p.mu.Unlock()
		for _, fn := range batch {
			fn()
		}
	}
}

func (p *officePreviewPlatform) staLoop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded)
	coInited := hr == 0 || hr == 1 // S_OK or S_FALSE
	if coInited {
		defer procCoUninitialize.Call()
	}

	tidRet, _, _ := procGetCurrentThreadId.Call()
	p.mu.Lock()
	p.tid = uint32(tidRet)
	p.mu.Unlock()

	// Ensure Win32 message queue exists before signaling ready.
	var msg winMSG
	procPostThreadMessageW.Call(tidRet, wmWakeWorker, 0, 0)
	close(p.readyCh)

	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		if msg.Message == wmWakeWorker {
			p.drainQueue()
			continue
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
		p.drainQueue()
	}
	p.unloadLocked()
}

func ensureOfficeHostWindowClass() *uint16 {
	officeHostClassOnce.Do(func() {
		name, _ := syscall.UTF16PtrFromString("AstrorderOfficePreviewHost")
		hInst, _, _ := procGetModuleHandleW.Call(0)
		wc := winWNDCLASSEXW{
			CbSize:        uint32(unsafe.Sizeof(winWNDCLASSEXW{})),
			LpfnWndProc:   syscall.NewCallback(officeHostWndProc),
			HInstance:     hInst,
			LpszClassName: name,
		}
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		officeHostClassName = name
	})
	return officeHostClassName
}

func officeHostWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch uint32(msg) {
	case wmEraseBkgnd:
		officeHostInstMu.RLock()
		inst := officeHostByHWND[hwnd]
		officeHostInstMu.RUnlock()
		if inst != nil {
			var rc winRECT
			procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
			brush, _, _ := procCreateSolidBrush.Call(uintptr(inst.bgColor))
			if brush != 0 {
				procFillRect.Call(wParam, uintptr(unsafe.Pointer(&rc)), brush)
				procDeleteObject.Call(brush)
				return 1
			}
		}
	case wmSize:
		officeHostInstMu.RLock()
		inst := officeHostByHWND[hwnd]
		officeHostInstMu.RUnlock()
		if inst != nil && inst.ph != nil {
			var rc winRECT
			procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
			if rc.Right > 0 && rc.Bottom > 0 {
				_ = comPreviewSetRect(inst.ph, &rc)
			}
		}
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}

func (p *officePreviewPlatform) mountPreviewLocked(
	ownerHWND uintptr,
	clsidStr string,
	winPath string,
	fileBytes []byte,
	scrX, scrY, pxW, pxH int32,
	bgColor uint32,
	visible bool,
) error {
	p.unloadLocked()
	p.bgColor = bgColor

	// Create owned borderless popup container HWND (renders crisply above DirectComposition!).
	cls := ensureOfficeHostWindowClass()
	hInst, _, _ := procGetModuleHandleW.Call(0)
	hwnd, _, lastErr := procCreateWindowExW.Call(
		wsExToolWindow,
		uintptr(unsafe.Pointer(cls)),
		0,
		wsPopup|wsClipChildren|wsClipSiblings,
		uintptr(scrX),
		uintptr(scrY),
		uintptr(pxW),
		uintptr(pxH),
		ownerHWND,
		0,
		hInst,
		0,
	)
	if hwnd == 0 {
		return fmt.Errorf("创建本机预览容器窗口失败: %v", lastErr)
	}
	p.hostHWND = hwnd
	p.ownerHWND = ownerHWND
	officeHostInstMu.Lock()
	officeHostByHWND[hwnd] = p
	officeHostInstMu.Unlock()

	clsidPtr, err := syscall.UTF16PtrFromString(clsidStr)
	if err != nil {
		p.unloadLocked()
		return err
	}
	var clsid winGUID
	if hr, _, _ := procCLSIDFromString.Call(uintptr(unsafe.Pointer(clsidPtr)), uintptr(unsafe.Pointer(&clsid))); int32(hr) < 0 {
		p.unloadLocked()
		return fmt.Errorf("无效的预览器 CLSID %s (0x%08x)", clsidStr, uint32(hr))
	}

	var ph *comUnknown
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsid)),
		0,
		clsctxLocalServer|clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIPreviewHandler)),
		uintptr(unsafe.Pointer(&ph)),
	)
	if int32(hr) < 0 || ph == nil {
		p.unloadLocked()
		return fmt.Errorf("启动本机 Office 预览组件失败 (0x%08x)", uint32(hr))
	}
	p.ph = ph

	if initErr := p.initializeHandlerLocked(ph, winPath, fileBytes); initErr != nil {
		p.unloadLocked()
		return initErr
	}

	// Optional visual background sync (ignore E_NOINTERFACE cleanly).
	if vis := comQueryInterface(ph, &iidIPreviewHandlerVisuals); vis != nil {
		_ = comCall1(vis, 3, uintptr(bgColor))
		comRelease(vis)
	}

	clientRC := winRECT{Left: 0, Top: 0, Right: pxW, Bottom: pxH}
	if hr := comPreviewSetWindow(ph, hwnd, &clientRC); int32(hr) < 0 {
		p.unloadLocked()
		return fmt.Errorf("绑定 Office 预览窗口失败 (0x%08x)", uint32(hr))
	}
	if visible && isParentWindowActiveAndVisible(ownerHWND) {
		procShowWindow.Call(hwnd, swShowNA)
	}
	if hr := comPreviewDoPreview(ph); int32(hr) < 0 {
		p.unloadLocked()
		return fmt.Errorf("Office 渲染预览失败 (0x%08x)", uint32(hr))
	}
	_ = comPreviewSetRect(ph, &clientRC)
	return nil
}

func (p *officePreviewPlatform) initializeHandlerLocked(ph *comUnknown, winPath string, fileBytes []byte) error {
	// 1. Prefer IInitializeWithStream when file bytes are in memory: zero file locking so the
	//    user can simultaneously edit and save the same .xlsx/.docx/.pptx in desktop Office!
	if len(fileBytes) > 0 {
		if initStream := comQueryInterface(ph, &iidIInitializeWithStream); initStream != nil {
			streamAddr, _, _ := procSHCreateMemStream.Call(uintptr(unsafe.Pointer(&fileBytes[0])), uintptr(len(fileBytes)))
			if streamAddr != 0 {
				hr := comCall2(initStream, 3, streamAddr, stgmRead)
				comRelease(initStream)
				if int32(hr) >= 0 {
					// Keep stream alive via QueryInterface/AddRef or raw release on unload via comUnknown.
					var stObj *comUnknown
					*(*uintptr)(unsafe.Pointer(&stObj)) = streamAddr
					p.stream = stObj
					return nil
				}
				var stObj *comUnknown
				*(*uintptr)(unsafe.Pointer(&stObj)) = streamAddr
				comRelease(stObj)
			} else {
				comRelease(initStream)
			}
		}
	}

	// 2. Try IInitializeWithFile (supported by Microsoft Office & WPS previewers).
	if winPath != "" {
		if initFile := comQueryInterface(ph, &iidIInitializeWithFile); initFile != nil {
			pathPtr, err := syscall.UTF16PtrFromString(winPath)
			if err == nil {
				hr := comCall2(initFile, 3, uintptr(unsafe.Pointer(pathPtr)), stgmRead)
				comRelease(initFile)
				if int32(hr) >= 0 {
					return nil
				}
			} else {
				comRelease(initFile)
			}
		}
	}

	// 3. Fallback: IInitializeWithItem via SHCreateItemFromParsingName.
	if winPath != "" {
		if initItem := comQueryInterface(ph, &iidIInitializeWithItem); initItem != nil {
			pathPtr, err := syscall.UTF16PtrFromString(winPath)
			if err == nil {
				var shellItem *comUnknown
				hrCreate, _, _ := procSHCreateItemFromParsing.Call(
					uintptr(unsafe.Pointer(pathPtr)),
					0,
					uintptr(unsafe.Pointer(&iidIShellItem)),
					uintptr(unsafe.Pointer(&shellItem)),
				)
				if int32(hrCreate) >= 0 && shellItem != nil {
					hr := comCall2(initItem, 3, uintptr(unsafe.Pointer(shellItem)), stgmRead)
					comRelease(shellItem)
					comRelease(initItem)
					if int32(hr) >= 0 {
						return nil
					}
				} else {
					comRelease(initItem)
				}
			} else {
				comRelease(initItem)
			}
		}
	}

	return fmt.Errorf("Office 预览组件无法加载该文档（可点击「默认应用」或切换至原生表/Web 视图）")
}

func isParentWindowActiveAndVisible(ownerHWND uintptr) bool {
	if ownerHWND == 0 {
		return false
	}
	vis, _, _ := procIsWindowVisible.Call(ownerHWND)
	iconic, _, _ := procIsIconic.Call(ownerHWND)
	return vis != 0 && iconic == 0
}

func (p *officePreviewPlatform) repositionLocked(ownerHWND uintptr, scrX, scrY, pxW, pxH int32, visible bool) {
	if p.hostHWND == 0 {
		return
	}
	procSetWindowPos.Call(
		p.hostHWND,
		0,
		uintptr(scrX),
		uintptr(scrY),
		uintptr(pxW),
		uintptr(pxH),
		swpNoZOrder|swpNoActivate,
	)
	if p.ph != nil {
		rc := winRECT{Left: 0, Top: 0, Right: pxW, Bottom: pxH}
		_ = comPreviewSetRect(p.ph, &rc)
	}
	p.applyVisibilityLocked(visible && isParentWindowActiveAndVisible(ownerHWND))
}

func (p *officePreviewPlatform) applyVisibilityLocked(show bool) {
	if p.hostHWND == 0 {
		return
	}
	if show {
		procShowWindow.Call(p.hostHWND, swShowNA)
	} else {
		procShowWindow.Call(p.hostHWND, swHide)
	}
}

func (p *officePreviewPlatform) unloadLocked() {
	if p.ph != nil {
		_ = comPreviewUnload(p.ph)
		comRelease(p.ph)
		p.ph = nil
	}
	if p.stream != nil {
		comRelease(p.stream)
		p.stream = nil
	}
	if p.hostHWND != 0 {
		hwnd := p.hostHWND
		p.hostHWND = 0
		p.ownerHWND = 0
		officeHostInstMu.Lock()
		delete(officeHostByHWND, hwnd)
		officeHostInstMu.Unlock()
		if ok, _, _ := procIsWindow.Call(hwnd); ok != 0 {
			procDestroyWindow.Call(hwnd)
		}
	}
}

// --- Minimal Zero-CGO COM VTable Helpers (go vet clean) ---

type comUnknown struct {
	vtbl *[16]uintptr
}

func comQueryInterface(obj *comUnknown, iid *winGUID) *comUnknown {
	if obj == nil || obj.vtbl == nil || iid == nil {
		return nil
	}
	var out *comUnknown
	hr, _, _ := syscall.SyscallN(obj.vtbl[0], uintptr(unsafe.Pointer(obj)), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if int32(hr) < 0 {
		return nil
	}
	return out
}

func comRelease(obj *comUnknown) {
	if obj == nil || obj.vtbl == nil {
		return
	}
	_, _, _ = syscall.SyscallN(obj.vtbl[2], uintptr(unsafe.Pointer(obj)))
}

func comCall1(obj *comUnknown, idx int, a1 uintptr) uintptr {
	hr, _, _ := syscall.SyscallN(obj.vtbl[idx], uintptr(unsafe.Pointer(obj)), a1)
	return hr
}

func comCall2(obj *comUnknown, idx int, a1, a2 uintptr) uintptr {
	hr, _, _ := syscall.SyscallN(obj.vtbl[idx], uintptr(unsafe.Pointer(obj)), a1, a2)
	return hr
}

func comPreviewSetWindow(ph *comUnknown, hwnd uintptr, rc *winRECT) uintptr {
	return comCall2(ph, 3, hwnd, uintptr(unsafe.Pointer(rc)))
}

func comPreviewSetRect(ph *comUnknown, rc *winRECT) uintptr {
	return comCall1(ph, 4, uintptr(unsafe.Pointer(rc)))
}

func comPreviewDoPreview(ph *comUnknown) uintptr {
	hr, _, _ := syscall.SyscallN(ph.vtbl[5], uintptr(unsafe.Pointer(ph)))
	return hr
}

func comPreviewUnload(ph *comUnknown) uintptr {
	hr, _, _ := syscall.SyscallN(ph.vtbl[6], uintptr(unsafe.Pointer(ph)))
	return hr
}
