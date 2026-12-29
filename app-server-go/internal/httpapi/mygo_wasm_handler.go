package httpapi

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	mygoWasmMountPath   = "/mygo"
	mygoWasmMountPrefix = "/mygo/"
	mygoWasmEnvVar      = "ASTRORDER_MYGO_WASM_DIR"
	mygoWasmMissingHint = "MyGo Web WASM bundle is not available on disk. To build it, run node scripts/desktop-mygo.mjs build-wasm\n"
)

type mygoWasmHandler struct {
	explicitDir string
	envDir      string
	staticRoot  string
	workDir     string
	exeDir      string
}

func newMyGoWasmHandler(explicitDir, staticRoot string) *mygoWasmHandler {
	wd, _ := os.Getwd()
	exeDir := ""
	if exePath, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exePath)
	}
	return newMyGoWasmHandlerWithContext(
		explicitDir,
		os.Getenv(mygoWasmEnvVar),
		staticRoot,
		wd,
		exeDir,
	)
}

func newMyGoWasmHandlerWithContext(explicitDir, envDir, staticRoot, workDir, exeDir string) *mygoWasmHandler {
	return &mygoWasmHandler{
		explicitDir: strings.TrimSpace(explicitDir),
		envDir:      strings.TrimSpace(envDir),
		staticRoot:  strings.TrimSpace(staticRoot),
		workDir:     strings.TrimSpace(workDir),
		exeDir:      strings.TrimSpace(exeDir),
	}
}

func isMyGoWasmPath(requestPath string) bool {
	return requestPath == mygoWasmMountPath || strings.HasPrefix(requestPath, mygoWasmMountPrefix)
}

// resolveRoot resolves the MyGo WASM bundle directory using the strict lookup order:
//  1. Options.MyGoWasmDir or ASTRORDER_MYGO_WASM_DIR (authoritative when configured)
//  2. <staticRoot>/../mygo-web or <staticRoot>/mygo (installed package layout)
//  3. Sibling workspace fallback astrorder-mygo/dist/web (dev/repo root layout)
func (h *mygoWasmHandler) resolveRoot() string {
	if h == nil {
		return ""
	}
	if h.explicitDir != "" {
		return resolveExistingDir(h.explicitDir)
	}
	if h.envDir != "" {
		return resolveExistingDir(h.envDir)
	}

	if h.staticRoot != "" {
		staticBases := staticDirBases(h.staticRoot)
		for _, base := range staticBases {
			if dir := resolveExistingDir(filepath.Join(base, "..", "mygo-web")); dir != "" {
				return dir
			}
		}
		for _, base := range staticBases {
			if dir := resolveExistingDir(filepath.Join(base, "mygo")); dir != "" {
				return dir
			}
		}
	}

	return findSiblingMyGoWasmDir(h.staticRoot, h.workDir, h.exeDir)
}

func staticDirBases(staticRoot string) []string {
	abs, err := filepath.Abs(staticRoot)
	if err != nil {
		return nil
	}
	bases := []string{abs}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil && resolved != "" && resolved != abs {
		bases = append(bases, resolved)
	}
	return bases
}

func findSiblingMyGoWasmDir(anchors ...string) string {
	seen := make(map[string]struct{}, 16)
	for _, anchor := range anchors {
		anchor = strings.TrimSpace(anchor)
		if anchor == "" {
			continue
		}
		abs, err := filepath.Abs(anchor)
		if err != nil {
			continue
		}
		dir := abs
		for depth := 0; depth <= 4; depth++ {
			if _, ok := seen[dir]; !ok {
				seen[dir] = struct{}{}
				candidate := filepath.Join(dir, "astrorder-mygo", "dist", "web")
				if resolved := resolveExistingDir(candidate); resolved != "" {
					return resolved
				}
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return ""
}

func resolveExistingDir(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return ""
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return ""
	}
	return resolved
}

func (h *mygoWasmHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		return
	}

	if r.URL.Path == mygoWasmMountPath {
		target := mygoWasmMountPrefix
		if r.URL.RawQuery != "" {
			target += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, target, http.StatusPermanentRedirect)
		return
	}

	subPath := strings.TrimPrefix(r.URL.Path, mygoWasmMountPrefix)
	if hasMyGoPathTraversal(subPath) || (r.URL.RawPath != "" && hasMyGoRawTraversal(strings.TrimPrefix(r.URL.RawPath, mygoWasmMountPrefix))) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	root := h.resolveRoot()
	if root == "" {
		writeMyGoWasmMissing(w, r)
		return
	}

	resolvedFile, info, err := resolveMyGoWasmFile(root, subPath)
	if err != nil {
		switch {
		case errors.Is(err, os.ErrPermission):
			http.Error(w, "forbidden", http.StatusForbidden)
		case errors.Is(err, errMyGoBundleIndexMissing):
			writeMyGoWasmMissing(w, r)
		default:
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			http.Error(w, "Not Found", http.StatusNotFound)
		}
		return
	}

	f, err := os.Open(resolvedFile)
	if err != nil {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}
	defer f.Close()

	ext := strings.ToLower(filepath.Ext(resolvedFile))
	if ct := mygoWasmContentType(ext); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", mygoWasmCacheControl(ext))
	w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
	w.Header().Set("Cross-Origin-Embedder-Policy", "credentialless")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

var errMyGoBundleIndexMissing = errors.New("mygo wasm bundle index.html missing")

func hasMyGoPathTraversal(subPath string) bool {
	if strings.ContainsRune(subPath, '\x00') {
		return true
	}
	normalized := strings.ReplaceAll(subPath, `\`, "/")
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func hasMyGoRawTraversal(rawSub string) bool {
	if hasMyGoPathTraversal(rawSub) {
		return true
	}
	lower := strings.ToLower(rawSub)
	if strings.Contains(lower, "%2e%2e") || strings.Contains(lower, "%5c..") || strings.Contains(lower, "..%5c") || strings.Contains(lower, "%00") {
		return true
	}
	if unescaped, err := url.PathUnescape(rawSub); err == nil && unescaped != rawSub {
		if hasMyGoPathTraversal(unescaped) {
			return true
		}
	}
	return false
}

func resolveMyGoWasmFile(root, subPath string) (string, os.FileInfo, error) {
	normalized := strings.ReplaceAll(subPath, `\`, "/")
	clean := path.Clean("/" + normalized)
	rel := strings.TrimPrefix(clean, "/")

	if rel == "" {
		indexPath := filepath.Join(root, "index.html")
		if resolved, info, ok := confinedRegularFile(root, indexPath); ok {
			return resolved, info, nil
		}
		if _, err := os.Lstat(indexPath); err == nil {
			return "", nil, os.ErrPermission
		}
		return "", nil, errMyGoBundleIndexMissing
	}

	candidate := filepath.Join(root, filepath.FromSlash(rel))
	if !isWithin(candidate, root) {
		return "", nil, os.ErrPermission
	}

	if linfo, err := os.Lstat(candidate); err == nil {
		if linfo.Mode()&os.ModeSymlink != 0 {
			resolved, info, ok := confinedRegularFile(root, candidate)
			if !ok {
				return "", nil, os.ErrPermission
			}
			return resolved, info, nil
		}
		if linfo.IsDir() {
			indexInDir := filepath.Join(candidate, "index.html")
			if resolved, info, ok := confinedRegularFile(root, indexInDir); ok {
				return resolved, info, nil
			}
			return "", nil, os.ErrNotExist
		}
		if resolved, info, ok := confinedRegularFile(root, candidate); ok {
			return resolved, info, nil
		}
		return "", nil, os.ErrPermission
	}

	// Missing explicit static assets (.wasm, .js, .css, .png, .svg, .ico, .map, etc.)
	// must always return 404 rather than falling back to index.html.
	if path.Ext(path.Base(clean)) != "" {
		return "", nil, os.ErrNotExist
	}

	// Extensionless unknown SPA routes under /mygo/ fall back to index.html.
	fallback := filepath.Join(root, "index.html")
	if resolved, info, ok := confinedRegularFile(root, fallback); ok {
		return resolved, info, nil
	}
	if _, err := os.Lstat(fallback); err == nil {
		return "", nil, os.ErrPermission
	}
	return "", nil, errMyGoBundleIndexMissing
}

func writeMyGoWasmMissing(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusNotFound)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, mygoWasmMissingHint)
	}
}

func mygoWasmContentType(ext string) string {
	switch ext {
	case ".wasm":
		return "application/wasm"
	case ".js", ".mjs":
		return "application/javascript; charset=utf-8"
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json", ".map":
		return "application/json; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".ico":
		return "image/x-icon"
	case ".woff":
		return "font/woff"
	case ".woff2":
		return "font/woff2"
	case ".ttf":
		return "font/ttf"
	default:
		return mime.TypeByExtension(ext)
	}
}

func mygoWasmCacheControl(ext string) string {
	switch ext {
	case ".html", ".htm", ".wasm":
		return "no-store"
	default:
		return "no-cache"
	}
}
