package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// OfficePreviewStageState captures the current status of the native OS Office preview host.
type OfficePreviewStageState struct {
	Supported   bool
	Loading     bool
	Ready       bool
	HandlerName string
	ActivePath  string
	Error       string
}

// IsOfficePreviewExt reports whether filePath has an extension eligible for
// native OS Office/Document Preview Handler embedding (.xlsx, .xls, .docx, .doc, .pptx, .ppt, .pdf).
func IsOfficePreviewExt(filePath string) bool {
	switch normalizedFileExt(filePath) {
	case ".xlsx", ".xls", ".docx", ".doc", ".pptx", ".ppt", ".pdf":
		return true
	default:
		return false
	}
}

func normalizedFileExt(filePath string) string {
	clean := strings.TrimSpace(filePath)
	if idx := strings.IndexAny(clean, "?#"); idx >= 0 {
		clean = clean[:idx]
	}
	clean = strings.ReplaceAll(clean, `\`, "/")
	return strings.ToLower(path.Ext(clean))
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// IsSSHConnection reports whether connID identifies a remote SSH target.
// Empty, "local", "wsl", and "wsl:<distro>" are treated as local/WSL; all other
// connection IDs (including UUIDs and custom connection names) are remote SSH.
func IsSSHConnection(connID string) bool {
	lc := strings.ToLower(strings.TrimSpace(connID))
	if lc == "" || lc == "local" || lc == "wsl" || strings.HasPrefix(lc, "wsl:") {
		return false
	}
	return true
}

func isSSHConn(connID string) bool {
	return IsSSHConnection(connID)
}

func extractWSLDistro(connID string) string {
	trimmed := strings.TrimSpace(connID)
	if len(trimmed) > 4 && strings.EqualFold(trimmed[:4], "wsl:") {
		return strings.TrimSpace(trimmed[4:])
	}
	return ""
}

// ResolveWindowsOpenPath translates local, WSL (/mnt/<drive>/... or POSIX /home/...),
// and Windows paths into a native Windows path suitable for ShellExecute / IPreviewHandler.
// For SSH remote sessions, returns ("", true) so callers can stage a local temp copy.
func ResolveWindowsOpenPath(rawPath, connectionID, fallbackWSLDistro string) (winPath string, isRemote bool) {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		return "", false
	}
	if isSSHConn(connectionID) {
		return "", true
	}
	// Already UNC path (\\wsl.localhost\..., \\server\share\...)
	if strings.HasPrefix(p, `\\`) {
		return strings.ReplaceAll(p, "/", `\`), false
	}
	// Already Windows drive path (C:\... or C:/...)
	if len(p) >= 2 && isASCIIAlpha(p[0]) && p[1] == ':' {
		drive := strings.ToUpper(p[:1])
		rest := strings.ReplaceAll(p[2:], "/", `\`)
		if rest == "" {
			rest = `\`
		} else if !strings.HasPrefix(rest, `\`) {
			rest = `\` + rest
		}
		return drive + ":" + rest, false
	}
	// WSL Windows drive mount (/mnt/c/Users/...)
	norm := strings.ReplaceAll(p, `\`, "/")
	if strings.HasPrefix(strings.ToLower(norm), "/mnt/") && len(norm) >= 6 && isASCIIAlpha(norm[5]) && (len(norm) == 6 || norm[6] == '/') {
		drive := strings.ToUpper(string(norm[5]))
		rest := ""
		if len(norm) > 6 {
			rest = strings.ReplaceAll(norm[6:], "/", `\`)
		}
		if rest == "" {
			rest = `\`
		}
		return drive + ":" + rest, false
	}
	// WSL Linux path (/home/...) -> \\wsl.localhost\<distro>\home\...
	if strings.HasPrefix(norm, "/") {
		distro := extractWSLDistro(connectionID)
		if distro == "" {
			distro = strings.TrimSpace(fallbackWSLDistro)
		}
		if distro == "" {
			distro = detectWindowsWSLDistro()
		}
		if distro != "" {
			return `\\wsl.localhost\` + distro + strings.ReplaceAll(norm, "/", `\`), false
		}
	}
	return p, false
}

// OpenPathSmart opens rawPath with the OS default application, translating WSL
// /mnt/<drive> and Linux POSIX paths into Windows paths on Windows hosts.
func OpenPathSmart(rawPath, connectionID string) error {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		return fmt.Errorf("文件路径为空")
	}
	if runtime.GOOS == "js" {
		return fmt.Errorf("浏览器模式不支持直接打开本地路径")
	}
	target := p
	if runtime.GOOS == "windows" {
		resolved, isRemote := ResolveWindowsOpenPath(p, connectionID, "")
		if isRemote {
			return fmt.Errorf("远端 SSH 文件需先下载至本机再打开")
		}
		if resolved != "" {
			target = resolved
		}
	}
	return OpenPath(target)
}

// StageOfficePreviewTempFile writes downloaded/remote bytes into a deterministic temp path
// under os.TempDir()/astrorder-office-preview so Windows IPreviewHandler or default Office
// can open SSH/remote or UNC-blocked files cleanly without modifying the original file.
func StageOfficePreviewTempFile(key, fileName string, data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("文件内容为空")
	}
	sum := sha256.Sum256([]byte(key))
	dir := filepath.Join(os.TempDir(), "astrorder-office-preview", hex.EncodeToString(sum[:8]))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	base := path.Base(strings.ReplaceAll(strings.TrimSpace(fileName), `\`, "/"))
	if base == "" || base == "." || base == "/" {
		base = "document.bin"
	}
	// Sanitize characters forbidden in Windows filenames.
	base = strings.NewReplacer(`<`, "_", `>`, "_", `:`, "_", `"`, "_", `/`, "_", `\`, "_", `|`, "_", `?`, "_", `*`, "_").Replace(base)
	outPath := filepath.Join(dir, base)
	if err := os.WriteFile(outPath, data, 0o600); err != nil {
		return "", err
	}
	return outPath, nil
}

// OfficePreviewByteFetcher fetches raw bytes for SSH remote or non-local files on demand.
type OfficePreviewByteFetcher func(ctx context.Context, fullPath, sessionID, connectionID string) ([]byte, error)

// OfficePreviewRequest describes a document to host inside the native OS Preview Handler.
type OfficePreviewRequest struct {
	FilePath     string
	SessionID    string
	ConnectionID string
	Dark         bool
	FetchBytes   OfficePreviewByteFetcher
}

var (
	wslDistroOnce   sync.Once
	cachedWSLDistro string
)

func detectWindowsWSLDistro() string {
	wslDistroOnce.Do(func() {
		cachedWSLDistro = probeWindowsWSLDistro()
	})
	return cachedWSLDistro
}

type officeUISub struct {
	ctx      *ui.Context
	onChange func()
}

// OfficePreviewHost embeds Windows Shell IPreviewHandler (Microsoft Excel, Word,
// PowerPoint, WPS, Edge PDF) directly inside the right Sidecar viewport bounds
// via an owned borderless Win32 host HWND (compatible with MyGo DirectComposition).
// On non-Windows or headless builds, Supported() returns false and all methods are safe no-ops.
type OfficePreviewHost struct {
	mu           sync.Mutex
	win          *mygo.Window
	stageEl      ui.Element
	occluded     bool
	dark         bool
	activeKey    string
	activePath   string
	handlerName  string
	loading      bool
	ready        bool
	lastErr      string
	gen          uint64
	lastBounds   ui.Rect
	hasBounds    bool
	unsubs       []func()
	nextSubID    uint64
	uiSubs       map[uint64]officeUISub
	platformImpl *officePreviewPlatform
}

// NewOfficePreviewHost constructs a lazy, zero-idle-cost native Office Preview Handler host.
func NewOfficePreviewHost() *OfficePreviewHost {
	return &OfficePreviewHost{}
}

// SubscribeUI registers onChange to run on the UI thread via c.Post whenever
// the OfficePreviewHost loading/ready/error status changes.
func (h *OfficePreviewHost) SubscribeUI(c *ui.Context, onChange func()) func() {
	if h == nil || c == nil || onChange == nil {
		return func() {}
	}
	h.mu.Lock()
	if h.uiSubs == nil {
		h.uiSubs = make(map[uint64]officeUISub)
	}
	h.nextSubID++
	id := h.nextSubID
	h.uiSubs[id] = officeUISub{ctx: c, onChange: onChange}
	h.mu.Unlock()
	return func() {
		h.mu.Lock()
		delete(h.uiSubs, id)
		h.mu.Unlock()
	}
}

func (h *OfficePreviewHost) notifyUI() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if len(h.uiSubs) == 0 {
		h.mu.Unlock()
		return
	}
	list := make([]officeUISub, 0, len(h.uiSubs))
	for _, sub := range h.uiSubs {
		list = append(list, sub)
	}
	h.mu.Unlock()
	for _, sub := range list {
		sub := sub
		sub.ctx.Post(sub.onChange)
	}
}
