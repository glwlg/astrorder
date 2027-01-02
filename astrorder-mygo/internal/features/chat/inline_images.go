package chat

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"astrorder.dev/mygo/internal/features/sidecar"
	"astrorder.dev/mygo/internal/state"
	"astrorder.dev/mygo/internal/theme"
)

const (
	maxInlineImageCards    = 24
	maxInlineImageBytes    = int64(12 * 1024 * 1024)
	maxCachedInlineBitmaps = 36
	maxInlineThumbSidePx   = 640
	maxCachedRawImageBytes = 1024 * 1024 // retain <=1MB raw bytes for instant Lightbox; larger images load via URL
)

// decodeChatThumbnail decodes an image capped at maxInlineThumbSidePx on its longest side
// so 4K screenshots occupy ~0.9 MB instead of ~15 MB in RAM while remaining crisp in 260×160 cards.
func decodeChatThumbnail(raw []byte) (*ui.Bitmap, error) {
	if len(raw) == 0 {
		return nil, os.ErrInvalid
	}
	if bmp, err := ui.DecodeBitmapScaled(raw, maxInlineThumbSidePx); err == nil && bmp != nil {
		return bmp, nil
	}
	return ui.DecodeBitmap(raw)
}

// inlineImageRef represents one extracted local or API image preview card beneath a message.
type inlineImageRef struct {
	Label    string
	Filename string
	FullPath string // resolved local/workspace file path (empty for pure http(s) URLs)
	URL      string // raw /api/v1/files/raw or http(s) URL
	CacheKey string
	IsHTTP   bool
}

var (
	mdLinkInlineRe   = regexp.MustCompile(`(!?)\[([^\]\r\n]*)\]\((<[^>\r\n]+>|(?:[^()\s\r\n]|\([^()\s\r\n]*\))+)(?:\s+"[^"]*")?\)`)
	inlineCodeTickRe = regexp.MustCompile("`+[^`\\r\\n]*`+")
	bareFileURLRe    = regexp.MustCompile(`file://[^\s)\]>"'` + "`" + `\r\n]+`)
	mediaLineRe      = regexp.MustCompile(`(?i)^MEDIA:\s*(.+)$`)
	nativeAttachRe   = regexp.MustCompile(`^\[Image attached at:\s*((?:[A-Za-z]:[\\/]|/|\\\\).+?)\](?:\s*\[screenshot\])?$`)
	atImageLineRe    = regexp.MustCompile(`^@image:((?:[A-Za-z]:[\\/]|/|\\\\)\S.*)$`)
)

func isInlineImagePath(raw string) bool {
	clean := strings.ToLower(strings.TrimSpace(raw))
	if idx := strings.IndexAny(clean, "?#"); idx >= 0 {
		clean = clean[:idx]
	}
	if clean == "" || strings.HasSuffix(clean, ".drawio.svg") || strings.HasSuffix(clean, ".excalidraw.svg") {
		return false
	}
	ext := path.Ext(strings.ReplaceAll(clean, `\`, "/"))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp":
		return true
	default:
		return false
	}
}

func isAPIImageURL(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	if !strings.HasPrefix(lower, "/api/v1/") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if strings.EqualFold(u.Path, "/api/v1/files/raw") {
		return isInlineImagePath(u.Query().Get("path"))
	}
	return isInlineImagePath(u.Path)
}

func isAbsoluteLocalFilePath(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(strings.ToLower(trimmed), "/api/") {
		return false
	}
	if strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, `\\`) {
		return true
	}
	if len(trimmed) >= 3 && ((trimmed[0] >= 'a' && trimmed[0] <= 'z') || (trimmed[0] >= 'A' && trimmed[0] <= 'Z')) && trimmed[1] == ':' && (trimmed[2] == '/' || trimmed[2] == '\\') {
		return true
	}
	return false
}

// parseLocalFileHrefWithLine extracts a clean local/workspace path AND optional 1-based
// line range (#L10, #L10-L20, :42, :42:5, :42-50) from any file:// or local link href.
func parseLocalFileHrefWithLine(raw string) (cleanPath string, line int, endLine int) {
	cleaned := strings.TrimSpace(raw)
	cleaned = strings.TrimPrefix(cleaned, "<")
	cleaned = strings.TrimSuffix(cleaned, ">")
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return "", 0, 0
	}

	parseHashLine := func(frag string) (int, int) {
		f := strings.TrimPrefix(strings.TrimSpace(frag), "#")
		if len(f) < 2 || (f[0] != 'L' && f[0] != 'l') {
			return 0, 0
		}
		rest := f[1:]
		if dash := strings.IndexByte(rest, '-'); dash > 0 {
			a := rest[:dash]
			b := strings.TrimPrefix(strings.TrimPrefix(rest[dash+1:], "L"), "l")
			n1, e1 := strconv.Atoi(a)
			if e1 != nil || n1 <= 0 {
				return 0, 0
			}
			n2, e2 := strconv.Atoi(b)
			if e2 == nil && n2 >= n1 {
				return n1, n2
			}
			return n1, n1
		}
		n1, e1 := strconv.Atoi(rest)
		if e1 != nil || n1 <= 0 {
			return 0, 0
		}
		return n1, n1
	}

	stripAndExtractLine := func(p string) (string, int, int) {
		var ln, endLn int
		if hashIdx := strings.IndexByte(p, '#'); hashIdx > 0 {
			ln, endLn = parseHashLine(p[hashIdx:])
			p = p[:hashIdx]
		}
		if colonIdx := strings.LastIndexByte(p, ':'); colonIdx > 1 {
			tail := p[colonIdx+1:]
			if dash := strings.IndexByte(tail, '-'); dash > 0 {
				if n1, e1 := strconv.Atoi(tail[:dash]); e1 == nil && n1 > 0 {
					if n2, e2 := strconv.Atoi(tail[dash+1:]); e2 == nil && n2 >= n1 {
						if ln == 0 {
							ln, endLn = n1, n2
						}
						p = p[:colonIdx]
						return strings.TrimSpace(p), ln, endLn
					}
				}
			} else if isAllDigits(tail) {
				n1, _ := strconv.Atoi(tail)
				prefix := p[:colonIdx]
				if prevColon := strings.LastIndexByte(prefix, ':'); prevColon > 1 && isAllDigits(prefix[prevColon+1:]) {
					if nLine, e2 := strconv.Atoi(prefix[prevColon+1:]); e2 == nil && nLine > 0 {
						if ln == 0 {
							ln, endLn = nLine, nLine
						}
						return strings.TrimSpace(prefix[:prevColon]), ln, endLn
					}
				}
				if n1 > 0 && ln == 0 {
					ln, endLn = n1, n1
				}
				p = prefix
			}
		}
		return strings.TrimSpace(p), ln, endLn
	}

	lower := strings.ToLower(cleaned)
	if strings.HasPrefix(lower, "file://") {
		if u, err := url.Parse(cleaned); err == nil {
			p := u.Path
			if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
				p = "//" + u.Host + p
			}
			if decoded, decErr := url.PathUnescape(p); decErr == nil {
				p = decoded
			}
			if len(p) >= 3 && p[0] == '/' && ((p[1] >= 'a' && p[1] <= 'z') || (p[1] >= 'A' && p[1] <= 'Z')) && p[2] == ':' {
				p = p[1:]
			}
			cp, ln, endLn := stripAndExtractLine(p)
			if ln == 0 && u.Fragment != "" {
				ln, endLn = parseHashLine(u.Fragment)
			}
			return cp, ln, endLn
		}
		rest := cleaned[len("file://"):]
		rest = strings.TrimPrefix(rest, "localhost")
		if len(rest) >= 3 && rest[0] == '/' && ((rest[1] >= 'a' && rest[1] <= 'z') || (rest[1] >= 'A' && rest[1] <= 'Z')) && rest[2] == ':' {
			rest = rest[1:]
		}
		return stripAndExtractLine(rest)
	}
	if strings.HasPrefix(lower, "file:") {
		rest := strings.TrimPrefix(cleaned, "file:")
		if len(rest) >= 3 && rest[0] == '/' && ((rest[1] >= 'a' && rest[1] <= 'z') || (rest[1] >= 'A' && rest[1] <= 'Z')) && rest[2] == ':' {
			rest = rest[1:]
		}
		return stripAndExtractLine(rest)
	}
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "mailto:") {
		if decoded, err := url.PathUnescape(cleaned); err == nil {
			cleaned = decoded
		}
		return stripAndExtractLine(cleaned)
	}
	return cleaned, 0, 0
}

// parseLocalFileHref strips angle brackets, file:// scheme, percent-encoding, and trailing #L10-L20 / :42 suffixes.
func parseLocalFileHref(raw string) string {
	p, _, _ := parseLocalFileHrefWithLine(raw)
	return p
}

func stripLineSuffix(p string) string {
	if idx := strings.Index(p, "#"); idx > 0 {
		p = p[:idx]
	}
	if idx := strings.LastIndex(p, ":"); idx > 1 && isAllDigits(p[idx+1:]) {
		p = p[:idx]
	}
	return strings.TrimSpace(p)
}

func resolveInlinePathWithWorkspace(rawPath, workspace string) string {
	p := strings.TrimSpace(rawPath)
	if p == "" || isAbsoluteLocalFilePath(p) {
		return p
	}
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		return p
	}
	if strings.Contains(ws, `\`) && !strings.Contains(ws, "/") {
		return strings.TrimRight(ws, `\`) + `\` + strings.ReplaceAll(p, "/", `\`)
	}
	return path.Join(ws, strings.ReplaceAll(p, `\`, "/"))
}

func normalizeComparableImageKey(raw string) string {
	s := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/"), "/")
	if len(s) >= 2 && s[1] == ':' {
		return strings.ToLower(s)
	}
	return s
}

func buildFilesRawAPIURL(fullPath, sessionID, connectionID string) string {
	q := url.Values{}
	q.Set("path", fullPath)
	if sessionID != "" {
		q.Set("session_id", sessionID)
	}
	if connectionID != "" {
		q.Set("connection_id", connectionID)
	}
	return "/api/v1/files/raw?" + q.Encode()
}

func formatInlineImageLabel(rawLabel, fallbackPath string) (label, filename string) {
	clean := fallbackPath
	if idx := strings.IndexAny(clean, "?#"); idx >= 0 {
		clean = clean[:idx]
	}
	if strings.HasPrefix(strings.ToLower(fallbackPath), "/api/v1/files/raw?") {
		if u, err := url.Parse(fallbackPath); err == nil {
			if pParam := u.Query().Get("path"); pParam != "" {
				clean = pParam
			}
		}
	}
	norm := strings.TrimRight(strings.ReplaceAll(clean, `\`, "/"), "/")
	filename = path.Base(norm)
	if filename == "" || filename == "." || filename == "/" {
		filename = "image.png"
	}

	stripped := strings.Trim(strings.TrimSpace(rawLabel), "`*_~ \t")
	if stripped == "" || isAbsoluteLocalFilePath(stripped) {
		return filename, filename
	}
	if strings.ContainsAny(stripped, `/\`) {
		ns := normalizeComparableImageKey(stripped)
		nf := normalizeComparableImageKey(fallbackPath)
		if nf == ns || strings.HasSuffix(nf, "/"+ns) {
			return filename, filename
		}
	}
	return stripped, filename
}

// extractInlineImageRefs scans message markdown (skipping fenced code blocks and inline code)
// for image links ([name.png](file:///...png), ![alt](...), MEDIA: ..., [Image attached at: ...],
// @image:..., and bare file:///...png), matching MarkdownContent.tsx & MessageBody.tsx 1:1.
func extractInlineImageRefs(text, workspace, sessionID, connectionID string, attachedNames map[string]bool) []inlineImageRef {
	if strings.TrimSpace(text) == "" {
		return nil
	}

	var out []inlineImageRef
	seen := make(map[string]bool)

	addTarget := func(rawLabel, rawTarget string) {
		if len(out) >= maxInlineImageCards {
			return
		}
		target := strings.TrimSpace(rawTarget)
		if target == "" {
			return
		}
		lower := strings.ToLower(target)

		var ref inlineImageRef
		switch {
		case strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://"):
			if !isInlineImagePath(target) {
				return
			}
			lbl, fname := formatInlineImageLabel(rawLabel, target)
			ref = inlineImageRef{
				Label:    lbl,
				Filename: fname,
				URL:      target,
				CacheKey: "url:" + target,
				IsHTTP:   true,
			}
		case isAPIImageURL(target):
			lbl, fname := formatInlineImageLabel(rawLabel, target)
			var fp string
			if u, err := url.Parse(target); err == nil {
				fp = u.Query().Get("path")
			}
			cacheKey := "url:" + target
			if fp != "" {
				cacheKey = "file:" + normalizeComparableImageKey(fp)
			}
			ref = inlineImageRef{
				Label:    lbl,
				Filename: fname,
				FullPath: fp,
				URL:      target,
				CacheKey: cacheKey,
			}
		default:
			parsed := parseLocalFileHref(target)
			if parsed == "" || !isInlineImagePath(parsed) {
				return
			}
			fullPath := resolveInlinePathWithWorkspace(parsed, workspace)
			lbl, fname := formatInlineImageLabel(rawLabel, fullPath)
			ref = inlineImageRef{
				Label:    lbl,
				Filename: fname,
				FullPath: fullPath,
				URL:      buildFilesRawAPIURL(fullPath, sessionID, connectionID),
				CacheKey: "file:" + normalizeComparableImageKey(fullPath),
			}
		}

		if attachedNames != nil && attachedNames[strings.ToLower(ref.Filename)] {
			return
		}
		if seen[ref.CacheKey] {
			return
		}
		seen[ref.CacheKey] = true
		out = append(out, ref)
	}

	lines := strings.Split(text, "\n")
	var fenceChar byte
	fenceLen := 0

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if fenceChar == 0 {
			if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
				ch := trimmed[0]
				n := 0
				for n < len(trimmed) && trimmed[n] == ch {
					n++
				}
				if n >= 3 {
					fenceChar = ch
					fenceLen = n
					continue
				}
			}
		} else {
			n := 0
			for n < len(trimmed) && trimmed[n] == fenceChar {
				n++
			}
			if n >= fenceLen && strings.TrimSpace(trimmed[n:]) == "" {
				fenceChar = 0
				fenceLen = 0
			}
			continue
		}

		if m := mediaLineRe.FindStringSubmatch(trimmed); len(m) == 2 {
			rawMedia := strings.Trim(strings.TrimSpace(m[1]), "<`\"'>")
			addTarget("", rawMedia)
			continue
		}
		if m := nativeAttachRe.FindStringSubmatch(trimmed); len(m) == 2 {
			addTarget("", m[1])
			continue
		}
		if m := atImageLineRe.FindStringSubmatch(trimmed); len(m) == 2 {
			addTarget("", m[1])
			continue
		}

		// Strip inline code spans before scanning links / bare file:// URLs.
		strippedLine := inlineCodeTickRe.ReplaceAllString(line, " ")
		if strings.Contains(strippedLine, "](") {
			matches := mdLinkInlineRe.FindAllStringSubmatch(strippedLine, -1)
			for _, m := range matches {
				if len(m) >= 4 {
					addTarget(m[2], m[3])
				}
			}
			// Also remove matched markdown links so bare file:// scan doesn't double-process them.
			strippedLine = mdLinkInlineRe.ReplaceAllString(strippedLine, " ")
		}
		if strings.Contains(strings.ToLower(strippedLine), "file://") {
			for _, raw := range bareFileURLRe.FindAllString(strippedLine, -1) {
				addTarget("", raw)
			}
		}
	}

	return out
}

// buildInlineImageRefForPath builds a single inlineImageRef from a tool or link path/URL
// (supporting local workspace paths, remote connection paths via /api/v1/files/raw,
// direct http(s) URLs, and data:image/... URIs).
func buildInlineImageRefForPath(rawTarget, workspace, sessionID, connectionID string) (inlineImageRef, bool) {
	target := strings.TrimSpace(rawTarget)
	target = strings.TrimPrefix(target, "<")
	target = strings.TrimSuffix(target, ">")
	target = strings.Trim(strings.TrimSpace(target), `"`)
	if target == "" {
		return inlineImageRef{}, false
	}
	lower := strings.ToLower(target)
	switch {
	case strings.HasPrefix(lower, "data:image/"):
		return inlineImageRef{
			Label:    "内联图片",
			Filename: "内联图片",
			URL:      target,
			CacheKey: "data:" + target,
		}, true
	case strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://"):
		lbl, fname := formatInlineImageLabel("", target)
		return inlineImageRef{
			Label:    lbl,
			Filename: fname,
			URL:      target,
			CacheKey: "url:" + target,
			IsHTTP:   true,
		}, true
	case isAPIImageURL(target):
		lbl, fname := formatInlineImageLabel("", target)
		var fp string
		if u, err := url.Parse(target); err == nil {
			fp = u.Query().Get("path")
		}
		cacheKey := "url:" + target
		if fp != "" {
			cacheKey = "file:" + normalizeComparableImageKey(fp)
		}
		return inlineImageRef{
			Label:    lbl,
			Filename: fname,
			FullPath: fp,
			URL:      target,
			CacheKey: cacheKey,
		}, true
	default:
		parsed := parseLocalFileHref(target)
		if parsed == "" {
			parsed = target
		}
		fullPath := resolveInlinePathWithWorkspace(parsed, workspace)
		lbl, fname := formatInlineImageLabel("", fullPath)
		return inlineImageRef{
			Label:    lbl,
			Filename: fname,
			FullPath: fullPath,
			URL:      buildFilesRawAPIURL(fullPath, sessionID, connectionID),
			CacheKey: "file:" + normalizeComparableImageKey(fullPath),
		}, true
	}
}

// getOrFetchInlineImageBitmap returns a cached thumbnail *ui.Bitmap or fetches it asynchronously
// via client.ReadFileBytes (with bounded LRU cache and zero per-frame decoding).
func (v *View) getOrFetchInlineImageBitmap(ref inlineImageRef, snap viewSnapshot) (bmp *ui.Bitmap, loading bool, failed bool) {
	if ref.CacheKey == "" {
		return nil, false, true
	}

	v.imgMu.RLock()
	if cached, ok := v.imgCache[ref.CacheKey]; ok && cached != nil {
		v.imgMu.RUnlock()
		return cached, false, false
	}
	isFailed := v.imgFailed[ref.CacheKey]
	isFetching := v.imgFetching[ref.CacheKey]
	v.imgMu.RUnlock()

	if isFailed {
		return nil, false, true
	}
	if isFetching {
		return nil, true, false
	}

	v.imgMu.Lock()
	if v.imgFetching[ref.CacheKey] {
		v.imgMu.Unlock()
		return nil, true, false
	}
	v.imgFetching[ref.CacheKey] = true
	v.imgMu.Unlock()

	go func(r inlineImageRef, sid, cid string) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		var raw []byte
		var err error
		switch {
		case strings.HasPrefix(strings.ToLower(r.URL), "data:image/"):
			if comma := strings.IndexByte(r.URL, ','); comma > 0 {
				raw, err = base64.StdEncoding.DecodeString(strings.TrimSpace(r.URL[comma+1:]))
			} else {
				err = os.ErrInvalid
			}
		case r.FullPath != "" && v.client != nil:
			raw, _, err = v.client.ReadFileBytes(ctx, r.FullPath, sid, cid, maxInlineImageBytes)
		case r.URL != "" && v.client != nil:
			raw, err = v.client.FetchBytes(ctx, r.URL)
		case r.FullPath != "" && filepath.IsAbs(r.FullPath):
			raw, err = os.ReadFile(r.FullPath)
		default:
			err = os.ErrNotExist
		}

		var decoded *ui.Bitmap
		if err == nil && len(raw) > 0 {
			decoded, err = decodeChatThumbnail(raw)
		}

		v.imgMu.Lock()
		delete(v.imgFetching, r.CacheKey)
		if err == nil && decoded != nil {
			v.putImageCacheLocked(r.CacheKey, decoded, raw)
			delete(v.imgFailed, r.CacheKey)
		} else {
			v.imgFailed[r.CacheKey] = true
		}
		v.imgMu.Unlock()
		v.streamRev.Notify()
	}(ref, snap.Session.ID, snap.Session.ConnectionID)

	return nil, true, false
}

func (v *View) putImageCacheLocked(key string, bmp *ui.Bitmap, raw []byte) {
	if _, exists := v.imgCache[key]; !exists {
		v.imgOrder = append(v.imgOrder, key)
		for len(v.imgOrder) > maxCachedInlineBitmaps {
			evict := v.imgOrder[0]
			v.imgOrder = v.imgOrder[1:]
			delete(v.imgCache, evict)
			delete(v.imgBytes, evict)
		}
	}
	v.imgCache[key] = bmp
	if len(raw) > 0 && len(raw) <= maxCachedRawImageBytes {
		v.imgBytes[key] = append([]byte(nil), raw...)
	} else {
		delete(v.imgBytes, key)
	}
}

func (v *View) openSidecarFile(fullPath string) {
	v.openSidecarForPath(fullPath)
}

func (v *View) openSidecarForPath(rawPath string) {
	trimmedRaw := strings.TrimSpace(rawPath)
	if strings.HasPrefix(trimmedRaw, "/api/v1/attachments/") {
		name := ""
		if parsed, err := url.Parse(trimmedRaw); err == nil {
			name = strings.TrimSpace(parsed.Query().Get("name"))
		}
		if classifyFileChip(name, "").SidecarTab == state.SidecarPreview {
			v.store.Update(func(st *state.State) {
				if st.Sidecar.SelectedFilePath != trimmedRaw {
					st.Sidecar.SelectedFileContent = ""
				}
				st.Sidecar.SelectedFilePath = trimmedRaw
				st.Sidecar.Error = ""
			})
			v.openSidecar(state.SidecarPreview)
			return
		}
	}
	clean, line, endLine := parseLocalFileHrefWithLine(rawPath)
	v.openSidecarForPathAtLine(clean, line, endLine)
}

func (v *View) openSidecarForPathAtLine(rawPath string, line, endLine int) {
	clean, parsedLine, parsedEnd := parseLocalFileHrefWithLine(rawPath)
	if clean == "" {
		clean = strings.TrimSpace(rawPath)
	}
	if clean == "" {
		return
	}
	if line <= 0 {
		line = parsedLine
		endLine = parsedEnd
	}
	snap := v.snapshot()
	fullPath := resolveInlinePathWithWorkspace(clean, snap.Session.Workspace)
	meta := classifyFileChip(baseNameOfPath(fullPath), "")
	if meta.SidecarTab == state.SidecarPreview {
		v.store.Update(func(st *state.State) {
			if st.Sidecar.SelectedFilePath != clean {
				st.Sidecar.SelectedFileContent = ""
			}
			st.Sidecar.SelectedFilePath = clean
			st.Sidecar.Error = ""
		})
		v.openSidecar(state.SidecarPreview)
		return
	}
	if line > 0 {
		sidecar.QueuePendingLineJump(clean, line, endLine)
		if fullPath != "" && fullPath != clean {
			sidecar.QueuePendingLineJump(fullPath, line, endLine)
		}
	}
	v.store.Update(func(st *state.State) {
		if st.Sidecar.SelectedFilePath != clean {
			st.Sidecar.SelectedFileContent = ""
		}
		st.Sidecar.SelectedFilePath = clean
		st.Sidecar.Error = ""
	})
	v.openSidecar(state.SidecarFiles)
}

// renderInlineImageCards renders the 1:1 WebView horizontal wrapping gallery of inline image
// preview cards beneath a message (matching Screenshot 2 & MarkdownContent.tsx).
func (v *View) renderInlineImageCards(p theme.Palette, snap viewSnapshot, msgID string, refs []inlineImageRef) {
	if len(refs) == 0 {
		return
	}

	// Build Lightbox gallery across all non-failed inline images in this message.
	type cardState struct {
		ref     inlineImageRef
		bmp     *ui.Bitmap
		loading bool
	}
	cards := make([]cardState, 0, len(refs))
	gallery := make([]state.LightboxImage, 0, len(refs))

	for _, ref := range refs {
		bmp, loading, failed := v.getOrFetchInlineImageBitmap(ref, snap)
		if failed {
			continue
		}
		resolvedURL := ref.URL
		if v.client != nil && resolvedURL != "" {
			resolvedURL = v.client.ResolveURL(resolvedURL)
		}
		gallery = append(gallery, state.LightboxImage{
			URL:     resolvedURL,
			Name:    ref.Filename,
			Caption: ref.Label,
			Bytes:   v.cachedBytesFor(ref.CacheKey, ref.URL),
		})
		cards = append(cards, cardState{ref: ref, bmp: bmp, loading: loading})
	}
	if len(cards) == 0 {
		return
	}

	stageBg := style.Hex("#F5F6F8")
	cardShadow := style.RGBA(15, 23, 42, 0.06)
	if p.Dark {
		stageBg = style.Hex("#15171C")
		cardShadow = style.RGBA(0, 0, 0, 0.32)
	}

	ui.Row().Key("inline-img-gallery-"+msgID).
		Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(10), style.Padding(4, 0, 0, 0)).
		Children(func() {
			for idx, item := range cards {
				idx := idx
				item := item
				ref := item.ref

				card := ui.Column().Key(fmt.Sprintf("inline-img-card-%s-%d", msgID, idx)).
					Style(
						style.Width(260),
						style.Radius(10),
						style.Background(p.CardBg),
						style.BorderWidth(1),
						style.BorderColor(p.Border),
						style.Hover(style.BorderColor(p.Blue.Alpha(0.55))),
						style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 4, Spread: 0, Color: cardShadow}),
						style.Overflow(style.Clip),
						style.NoShrink(true),
					)

				card.Children(func() {
					// Top preview thumbnail stage (260x160 container -> 244x144 Contain inside padded neutral stage, 1:1 Screenshot 2).
					thumb := ui.Box().
						Key(fmt.Sprintf("inline-img-thumb-%s-%d", msgID, idx)).
						Style(style.Width(260), style.Height(160), style.Padding(8), style.Background(stageBg), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer)).
						Tooltip("点击放大查看：" + ref.Label).
						Label("查看图片 " + ref.Filename)
					thumb.Children(func() {
						if item.bmp != nil {
							ui.Image(item.bmp).Fit(ui.Contain).Style(style.Width(244), style.Height(144), style.Radius(5))
						} else if item.loading {
							ui.Column().Style(style.Align(style.Center), style.Justify(style.Center), style.Gap(6)).Children(func() {
								theme.LiveSpinner(p, 18)
								ui.Text("加载预览…").Style(style.FontSize(11), style.TextColor(p.Subtle), style.SingleLine(true))
							})
						} else {
							svgIcon("image", 24, p.Subtle)
						}
					})
					thumb.OnClick(func() {
						openGallery := append([]state.LightboxImage(nil), gallery...)
						for gi := range openGallery {
							if len(openGallery[gi].Bytes) == 0 && gi < len(cards) {
								openGallery[gi].Bytes = v.cachedBytesFor(cards[gi].ref.CacheKey, cards[gi].ref.URL)
							}
						}
						if v.cb.OnOpenLightbox != nil || v.store != nil {
							v.openLightbox(openGallery, idx)
						} else if ref.FullPath != "" {
							v.openSidecarFile(ref.FullPath)
						}
					})

					// Bottom crisp footer bar: filename on left + download/open icon button on right.
					ui.Row().
						Style(style.Width(style.Percent(100)), style.Height(34), style.Padding(0, 8, 0, 10), style.Gap(6), style.Align(style.Center), style.Background(p.CardBg), style.BorderColor(p.Border), style.BorderWidth(1, 0, 0, 0)).
						Children(func() {
							captionBtn := ui.Row().
								Style(style.Grow(1), style.MinWidth(0), style.Height(24), style.Align(style.Center), style.Cursor(style.CursorPointer)).
								Tooltip(ref.FullPath)
							captionBtn.Children(func() {
								ui.Text(ref.Label).
									Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(p.Ink), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
							})
							captionBtn.OnClick(func() {
								if ref.FullPath != "" {
									v.openSidecarFile(ref.FullPath)
								} else {
									v.openLightbox(gallery, idx)
								}
							})

							dlBtn := ui.Box().
								Key(fmt.Sprintf("inline-img-dl-%s-%d", msgID, idx)).
								Style(
									style.Width(24),
									style.Height(24),
									style.Radius(6),
									style.Align(style.Center),
									style.Justify(style.Center),
									style.TextColor(p.Muted),
									style.Hover(style.Background(p.BlueSoft), style.TextColor(p.Blue)),
									style.Cursor(style.CursorPointer),
									style.NoShrink(true),
								).
								Tooltip("下载 / 打开 " + ref.Filename).
								Label("下载 " + ref.Filename)

							dlBtn.Children(func() {
								if svg := theme.Icon("download"); svg != nil {
									ui.Icon(svg).Style(style.Width(13.5), style.Height(13.5), style.NoShrink(true))
								}
							})
							dlBtn.OnClick(func() {
								raw := v.cachedBytesFor(ref.CacheKey, ref.URL)
								if len(raw) > 0 {
									go v.saveOrOpenImage(ref.Filename, ref.FullPath, raw)
								} else if ref.FullPath != "" {
									v.openSidecarFile(ref.FullPath)
								} else if ref.URL != "" {
									v.openExternalURLWithFeedback(ref.URL)
								}
							})
						})
				})
			}
		})
}
