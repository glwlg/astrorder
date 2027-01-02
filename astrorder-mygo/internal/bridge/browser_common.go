package bridge

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
)

var (
	// ErrPopupBlocked is returned by OpenExternal in browser WASM builds when
	// window.open returns null (popup blocker or invocation outside a user gesture).
	ErrPopupBlocked = errors.New("浏览器拦截了新标签页弹窗，请允许本站弹窗或复制链接后打开")
	// ErrClipboardUnavailable is returned when writing to the browser clipboard
	// fails in both navigator.clipboard and the execCommand('copy') fallback.
	ErrClipboardUnavailable = errors.New("当前浏览器环境不支持写入剪贴板")
	// ErrDownloadTooLarge is returned when an in-memory Blob download exceeds the
	// WASM safety ceiling and should use streaming URL download instead.
	ErrDownloadTooLarge = errors.New("文件体积超过浏览器内存下载上限，请改用流式下载")
	// ErrDownloadUnavailable is returned when browser file downloads are invoked
	// outside a browser DOM environment.
	ErrDownloadUnavailable = errors.New("当前运行环境不支持浏览器下载")
)

const (
	// MaxBrowserBlobDownloadBytes caps in-memory WASM Blob downloads at 64 MiB so
	// large workspace files never exhaust WASM linear memory (use streaming URL instead).
	MaxBrowserBlobDownloadBytes = 64 * 1024 * 1024

	// InlineSrcDocPathPrefix identifies virtual inline preview documents registered
	// in memory and rendered via strict sandboxed <iframe srcdoc="..."> in WASM.
	InlineSrcDocPathPrefix = "/__astrorder_srcdoc/"

	maxSrcDocEntries = 32
)

// IframeSecurityPolicy defines the HTML sandbox and Permissions-Policy allow
// attributes applied to a DOM <iframe> based on target URL origin and route trust.
type IframeSecurityPolicy struct {
	SameOrigin bool
	IsSrcDoc   bool
	Allow      string
	Sandbox    string
}

// SanitizeDownloadFilename strips path separators and control characters from a
// suggested browser download filename, guaranteeing a safe non-empty basename.
func SanitizeDownloadFilename(name string) string {
	s := strings.TrimSpace(name)
	if s != "" {
		s = strings.ReplaceAll(s, `\`, "/")
		s = path.Base(s)
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r == '"' || r == '/' || r == '\\' {
			continue
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if out == "" || out == "." || out == ".." {
		return "download.bin"
	}
	return out
}

// DetectDownloadMIME resolves an appropriate Content-Type for browser Blob downloads
// using the filename extension first and falling back to content sniffing.
func DetectDownloadMIME(filename string, data []byte) string {
	ext := strings.ToLower(path.Ext(strings.TrimSpace(filename)))
	switch ext {
	case ".md", ".markdown":
		return "text/markdown;charset=utf-8"
	case ".txt", ".log":
		return "text/plain;charset=utf-8"
	case ".json":
		return "application/json;charset=utf-8"
	case ".html", ".htm":
		return "text/html;charset=utf-8"
	case ".svg":
		return "image/svg+xml;charset=utf-8"
	case ".css":
		return "text/css;charset=utf-8"
	case ".js", ".mjs", ".cjs":
		return "text/javascript;charset=utf-8"
	case ".xml", ".drawio":
		return "application/xml;charset=utf-8"
	case ".csv":
		return "text/csv;charset=utf-8"
	case ".tsv":
		return "text/tab-separated-values;charset=utf-8"
	case ".yaml", ".yml":
		return "application/yaml;charset=utf-8"
	case ".sql":
		return "application/sql;charset=utf-8"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".bmp":
		return "image/bmp"
	case ".pdf":
		return "application/pdf"
	case ".zip":
		return "application/zip"
	case ".gz":
		return "application/gzip"
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".m4a":
		return "audio/mp4"
	}
	if len(data) > 0 {
		if detected := strings.TrimSpace(http.DetectContentType(data)); detected != "" {
			return detected
		}
	}
	return "application/octet-stream"
}

// BuildRawFileDownloadURL builds a backend streaming download URL
// (/api/v1/files/raw?...&download=1) so browsers can download arbitrarily large
// workspace files directly through the native download manager without buffering
// bytes inside WASM linear memory.
func BuildRawFileDownloadURL(baseURL, fullPath, sessionID, connectionID, token string) string {
	fullPath = strings.TrimSpace(fullPath)
	if fullPath == "" {
		return ""
	}
	q := url.Values{}
	q.Set("path", fullPath)
	q.Set("download", "1")
	if sid := strings.TrimSpace(sessionID); sid != "" {
		q.Set("session_id", sid)
	}
	if cid := strings.TrimSpace(connectionID); cid != "" {
		q.Set("connection_id", cid)
	}
	if tok := strings.TrimSpace(token); tok != "" {
		q.Set("token", tok)
	}
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	return base + "/api/v1/files/raw?" + q.Encode()
}

// ValidateExternalURL ensures an external link target uses a safe scheme before
// invoking window.open or browser download anchors.
func ValidateExternalURL(rawURL string) (string, error) {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return "", ErrEmptyURL
	}
	if strings.ContainsAny(u, "\r\n\x00") {
		return "", errors.New("bridge: invalid control characters in URL")
	}
	if strings.HasPrefix(u, "//") {
		return "", errors.New("bridge: protocol-relative URL is not allowed")
	}
	if strings.HasPrefix(u, "/") {
		return u, nil
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return "", fmt.Errorf("bridge: invalid URL: %w", err)
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https", "mailto", "blob":
		return u, nil
	default:
		return "", fmt.Errorf("bridge: unsupported URL scheme %q", parsed.Scheme)
	}
}

func normalizedOrigin(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.EqualFold(raw, "null") {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := u.Port()
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return scheme + "://" + host + ":" + port, true
}

// IsTrustedPostMessageOrigin verifies that a DOM MessageEvent.origin strictly
// matches the top-level Astrorder page origin (rejecting opaque "null" origins
// and any cross-origin sender).
func IsTrustedPostMessageOrigin(eventOrigin, pageOrigin string) bool {
	evNorm, ok1 := normalizedOrigin(eventOrigin)
	pgNorm, ok2 := normalizedOrigin(pageOrigin)
	return ok1 && ok2 && evNorm == pgNorm
}

// IsSrcDocURL reports whether targetURL references an in-memory sandboxed srcdoc
// preview registered via RegisterSrcDocHTML.
func IsSrcDocURL(targetURL string) bool {
	_, ok := extractSrcDocID(targetURL)
	return ok
}

func extractSrcDocID(targetURL string) (string, bool) {
	raw := strings.TrimSpace(targetURL)
	if raw == "" {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	p := u.Path
	if !strings.HasPrefix(p, InlineSrcDocPathPrefix) {
		return "", false
	}
	id := strings.TrimPrefix(p, InlineSrcDocPathPrefix)
	id = strings.Trim(id, "/")
	if id == "" || strings.Contains(id, "/") {
		return "", false
	}
	return id, true
}

// ResolveIframeSecurityPolicy determines strict sandbox & Permissions-Policy
// attributes for an embedded DOM <iframe>:
//   - Virtual srcdoc inline previews: opaque sandbox="allow-scripts" (NO allow-same-origin),
//     empty allow attribute so untrusted HTML/SVG cannot read cookies or call APIs.
//   - Same-origin /api/v1/files/raw workspace files: restricted allow="fullscreen" only.
//   - Trusted same-origin Astrorder SPA routes: full clipboard/fullscreen/microphone, no sandbox.
//   - External / cross-origin URLs (e.g. /viewer?url=https://...): strict sandbox
//     ("allow-scripts allow-same-origin allow-forms allow-popups allow-popups-to-escape-sandbox")
//     and allow="fullscreen" (NEVER delegating microphone or clipboard access).
func ResolveIframeSecurityPolicy(targetURL, pageOrigin string) IframeSecurityPolicy {
	raw := strings.TrimSpace(targetURL)
	if IsSrcDocURL(raw) {
		return IframeSecurityPolicy{
			SameOrigin: false,
			IsSrcDoc:   true,
			Allow:      "",
			Sandbox:    "allow-scripts",
		}
	}

	u, err := url.Parse(raw)
	sameOrigin := false
	reqPath := ""
	if err == nil && u != nil {
		reqPath = u.Path
		if u.Scheme == "" && u.Host == "" && strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
			sameOrigin = true
		} else {
			sameOrigin = IsTrustedPostMessageOrigin(raw, pageOrigin)
		}
	}

	if sameOrigin {
		// Workspace raw files served from /api/v1/files/raw must never inherit
		// microphone or clipboard permissions.
		if strings.HasPrefix(reqPath, "/api/v1/files/raw") {
			return IframeSecurityPolicy{
				SameOrigin: true,
				IsSrcDoc:   false,
				Allow:      "fullscreen",
				Sandbox:    "allow-scripts allow-forms",
			}
		}
		return IframeSecurityPolicy{
			SameOrigin: true,
			IsSrcDoc:   false,
			Allow:      "clipboard-read; clipboard-write; fullscreen; microphone",
			Sandbox:    "",
		}
	}

	// Third-party external URL (e.g. /viewer?url=https://...): converge permissions
	// tightly and withhold clipboard/microphone delegation.
	return IframeSecurityPolicy{
		SameOrigin: false,
		IsSrcDoc:   false,
		Allow:      "fullscreen",
		Sandbox:    "allow-scripts allow-same-origin allow-forms allow-popups allow-popups-to-escape-sandbox",
	}
}

var (
	srcDocMu    sync.RWMutex
	srcDocStore = make(map[string]string)
	srcDocOrder []string
)

// RegisterSrcDocHTML registers an HTML document in a bounded in-memory ring and
// returns a stable virtual URL (/__astrorder_srcdoc/<hash>) recognized by
// WebHost.Ensure in WASM builds to render inside a sandboxed <iframe srcdoc>.
func RegisterSrcDocHTML(htmlDoc string) string {
	sum := sha256.Sum256([]byte(htmlDoc))
	id := hex.EncodeToString(sum[:12])

	srcDocMu.Lock()
	if _, exists := srcDocStore[id]; !exists {
		srcDocStore[id] = htmlDoc
		srcDocOrder = append(srcDocOrder, id)
		for len(srcDocOrder) > maxSrcDocEntries {
			evict := srcDocOrder[0]
			srcDocOrder = srcDocOrder[1:]
			delete(srcDocStore, evict)
		}
	} else {
		srcDocStore[id] = htmlDoc
	}
	srcDocMu.Unlock()

	return InlineSrcDocPathPrefix + id
}

// LookupSrcDocHTML resolves a virtual srcdoc URL (even if query params such as
// ?token=... were appended by plugins_host) back to its registered HTML document.
func LookupSrcDocHTML(targetURL string) (string, bool) {
	id, ok := extractSrcDocID(targetURL)
	if !ok {
		return "", false
	}
	srcDocMu.RLock()
	doc, exists := srcDocStore[id]
	srcDocMu.RUnlock()
	return doc, exists
}

// BuildInlinePreviewHTMLDocument builds a self-contained HTML document for safe
// sandboxed <iframe srcdoc> rendering of inline HTML, SVG, Mermaid, Draw.io,
// Excalidraw, and Three.js/3D artifacts in browser WASM builds.
func BuildInlinePreviewHTMLDocument(kind, title, code string) string {
	k := strings.ToLower(strings.TrimSpace(kind))
	safeTitle := html.EscapeString(strings.TrimSpace(title))
	if safeTitle == "" {
		safeTitle = "Astrorder Preview"
	}

	switch k {
	case "html":
		trimmed := strings.TrimSpace(code)
		lower := strings.ToLower(trimmed)
		if strings.Contains(lower, "<html") || strings.Contains(lower, "<!doctype") {
			return trimmed
		}
		return fmt.Sprintf(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1" />
<title>%s</title>
<style>
  :root { color-scheme: light dark; }
  html, body { margin: 0; padding: 16px; font-family: system-ui, -apple-system, sans-serif; background: #F5F4F0; color: #1C1917; }
  @media (prefers-color-scheme: dark) { html, body { background: #131416; color: #ECEBE7; } }
</style>
</head>
<body>%s</body>
</html>`, safeTitle, code)

	case "svg":
		return fmt.Sprintf(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1" />
<title>%s</title>
<style>
  :root { color-scheme: light dark; --bg:#F5F4F0; --card:#FFFFFF; --border:#E2DFD7; --ink:#1C1917; --muted:#78716C; }
  @media (prefers-color-scheme: dark) { :root { --bg:#131416; --card:#1B1C20; --border:#2A2C31; --ink:#ECEBE7; --muted:#9A9893; } }
  * { box-sizing: border-box; }
  html, body { margin: 0; width: 100%%; height: 100%%; background: var(--bg); color: var(--ink); font: 12px/1.4 system-ui, -apple-system, sans-serif; display: flex; flex-direction: column; overflow: hidden; }
  .bar { display: flex; align-items: center; justify-content: space-between; padding: 6px 12px; border-bottom: 1px solid var(--border); background: var(--card); gap: 8px; }
  .title { font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .ctrls { display: flex; gap: 6px; }
  button { border: 1px solid var(--border); background: var(--bg); color: var(--ink); border-radius: 6px; padding: 3px 8px; cursor: pointer; font: inherit; }
  .stage { flex: 1; overflow: auto; display: flex; align-items: center; justify-content: center; padding: 16px; }
  .canvas { transform-origin: center center; transition: transform 100ms ease-out; }
  .canvas svg { max-width: 92vw; max-height: 84vh; height: auto; display: block; }
</style>
</head>
<body>
  <div class="bar"><span class="title">%s</span><div class="ctrls"><button id="zm">-</button><button id="zr">100%%</button><button id="zp">+</button></div></div>
  <div class="stage"><div class="canvas" id="cv">%s</div></div>
  <script>
    (function(){
      var scale = 1, cv = document.getElementById('cv'), zr = document.getElementById('zr');
      function apply(){ cv.style.transform = 'scale(' + scale.toFixed(2) + ')'; zr.textContent = Math.round(scale * 100) + '%%'; }
      document.getElementById('zp').onclick = function(){ scale = Math.min(4, scale + 0.25); apply(); };
      document.getElementById('zm').onclick = function(){ scale = Math.max(0.25, scale - 0.25); apply(); };
      zr.onclick = function(){ scale = 1; apply(); };
    })();
  </script>
</body>
</html>`, safeTitle, safeTitle, code)

	case "mermaid", "drawio", "excalidraw", "three":
		return buildDiagramSrcDocHTML(k, safeTitle, code)

	default:
		return fmt.Sprintf(`<!doctype html>
<html lang="zh-CN">
<head><meta charset="utf-8" /><title>%s</title>
<style>body{margin:0;padding:16px;background:#F5F4F0;color:#1C1917;font:12.5px/1.5 ui-monospace,monospace}@media(prefers-color-scheme:dark){body{background:#131416;color:#ECEBE7}}pre{white-space:pre-wrap;word-break:break-word;margin:0}</style>
</head><body><pre>%s</pre></body></html>`, safeTitle, html.EscapeString(code))
	}
}

func buildDiagramSrcDocHTML(kind, safeTitle, code string) string {
	encodedPayload, _ := json.Marshal(code)
	// Prevent accidental </script> termination inside inline JSON string.
	safeJSON := strings.ReplaceAll(string(encodedPayload), "</", "<\\/")
	kindBadge := strings.ToUpper(kind)

	return fmt.Sprintf(`<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1" />
<title>%s</title>
<style>
  :root { color-scheme: light dark; --bg:#F5F4F0; --card:#FFFFFF; --well:#F0EEE8; --border:#E2DFD7; --ink:#1C1917; --muted:#78716C; --accent:#E85D04; --node:#FFFFFF; }
  @media (prefers-color-scheme: dark) { :root { --bg:#131416; --card:#1B1C20; --well:#141519; --border:#2A2C31; --ink:#ECEBE7; --muted:#9A9893; --accent:#F97316; --node:#202228; } }
  * { box-sizing: border-box; }
  html, body { margin: 0; width: 100%%; height: 100%%; background: var(--bg); color: var(--ink); font: 12px/1.45 system-ui, -apple-system, sans-serif; display: flex; flex-direction: column; overflow: hidden; }
  .bar { display: flex; align-items: center; justify-content: space-between; padding: 7px 12px; border-bottom: 1px solid var(--border); background: var(--card); gap: 8px; flex-shrink: 0; }
  .head { display: flex; align-items: center; gap: 8px; min-width: 0; }
  .badge { font: 600 10px/1 ui-monospace, monospace; padding: 3px 7px; border-radius: 999px; background: color-mix(in srgb, var(--accent) 14%%, transparent); color: var(--accent); flex-shrink: 0; }
  .title { font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .ctrls { display: flex; gap: 6px; flex-shrink: 0; }
  button { border: 1px solid var(--border); background: var(--bg); color: var(--ink); border-radius: 6px; padding: 3px 8px; cursor: pointer; font: inherit; }
  button.active { border-color: var(--accent); color: var(--accent); }
  .stage { flex: 1; overflow: auto; padding: 16px; display: flex; align-items: flex-start; justify-content: center; }
  .svg-wrap { transform-origin: top center; transition: transform 100ms ease-out; max-width: 100%%; }
  pre.src { display: none; margin: 0; padding: 14px; width: 100%%; border-radius: 10px; border: 1px solid var(--border); background: var(--card); color: var(--ink); font: 12px/1.55 ui-monospace, SFMono-Regular, Menlo, monospace; white-space: pre-wrap; word-break: break-word; }
  .show-src .svg-wrap { display: none; }
  .show-src pre.src { display: block; }
</style>
</head>
<body>
  <div class="bar">
    <div class="head"><span class="badge">%s</span><span class="title">%s</span></div>
    <div class="ctrls">
      <button id="zm">-</button>
      <button id="zr">100%%</button>
      <button id="zp">+</button>
      <button id="toggle-src">源码</button>
    </div>
  </div>
  <div class="stage" id="stage">
    <div class="svg-wrap" id="svg-wrap"></div>
    <pre class="src" id="src-view"></pre>
  </div>
  <script>
    (function(){
      var KIND = %q;
      var CODE = %s;
      var stage = document.getElementById('stage');
      var wrap = document.getElementById('svg-wrap');
      var srcView = document.getElementById('src-view');
      srcView.textContent = CODE;
      var scale = 1;
      function applyScale(){ wrap.style.transform = 'scale(' + scale.toFixed(2) + ')'; document.getElementById('zr').textContent = Math.round(scale * 100) + '%%'; }
      document.getElementById('zp').onclick = function(){ scale = Math.min(3, scale + 0.2); applyScale(); };
      document.getElementById('zm').onclick = function(){ scale = Math.max(0.4, scale - 0.2); applyScale(); };
      document.getElementById('zr').onclick = function(){ scale = 1; applyScale(); };
      document.getElementById('toggle-src').onclick = function(e){
        var on = stage.classList.toggle('show-src');
        e.currentTarget.classList.toggle('active', on);
      };

      function esc(s){ return String(s||'').replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;').replace(/"/g,'&quot;'); }
      function renderFallback(){ stage.classList.add('show-src'); document.getElementById('toggle-src').classList.add('active'); }

      function renderMermaidOffline(src){
        var lines = src.split(/\r?\n/).map(function(l){ return l.trim(); }).filter(function(l){ return l && !l.startsWith('%%%%'); });
        if (!lines.length) return false;
        var head = lines[0].toLowerCase();
        // Sequence diagram renderer
        if (head.startsWith('sequencediagram')) {
          var actors = [], actorIdx = {}, msgs = [];
          function addActor(name){
            name = name.trim();
            if (!name) return;
            if (actorIdx[name] === undefined) { actorIdx[name] = actors.length; actors.push(name); }
          }
          for (var i = 1; i < lines.length; i++) {
            var mPart = lines[i].match(/^(?:participant|actor)\s+([^\s]+)(?:\s+as\s+(.+))?$/i);
            if (mPart) { addActor(mPart[1]); continue; }
            var mMsg = lines[i].match(/^([^\s:-]+)\s*(--?>>?|--?x|--?\)|->)\s*([^\s:]+)\s*:\s*(.*)$/);
            if (mMsg) { addActor(mMsg[1]); addActor(mMsg[3]); msgs.push({from:mMsg[1], to:mMsg[3], dashed:mMsg[2].indexOf('--')===0, label:mMsg[4]}); }
          }
          if (!actors.length) return false;
          var colW = 160, padX = 32, topY = 24, rowH = 44;
          var w = Math.max(420, padX*2 + actors.length * colW);
          var h = topY + 64 + Math.max(1, msgs.length) * rowH + 36;
          var out = ['<svg xmlns="http://www.w3.org/2000/svg" width="'+w+'" height="'+h+'" viewBox="0 0 '+w+' '+h+'">'];
          out.push('<defs><marker id="arr" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse"><path d="M 0 1 L 10 5 L 0 9 z" fill="var(--accent)"/></marker></defs>');
          actors.forEach(function(a, idx){
            var cx = padX + idx * colW + colW/2;
            out.push('<line x1="'+cx+'" y1="'+(topY+34)+'" x2="'+cx+'" y2="'+(h-20)+'" stroke="var(--border)" stroke-dasharray="4 4"/>');
            out.push('<rect x="'+(cx-58)+'" y="'+topY+'" width="116" height="34" rx="8" fill="var(--node)" stroke="var(--border)" stroke-width="1.2"/>');
            out.push('<text x="'+cx+'" y="'+(topY+21)+'" text-anchor="middle" fill="var(--ink)" font-size="12" font-weight="600">'+esc(a.slice(0,18))+'</text>');
          });
          msgs.forEach(function(m, idx){
            var y = topY + 66 + idx * rowH;
            var x1 = padX + actorIdx[m.from]*colW + colW/2;
            var x2 = padX + actorIdx[m.to]*colW + colW/2;
            var dash = m.dashed ? ' stroke-dasharray="5 3"' : '';
            if (x1 === x2) {
              out.push('<path d="M '+x1+' '+y+' H '+(x1+44)+' V '+(y+18)+' H '+(x1+4)+'" fill="none" stroke="var(--accent)" stroke-width="1.5"'+dash+' marker-end="url(#arr)"/>');
              out.push('<text x="'+(x1+50)+'" y="'+(y+12)+'" fill="var(--ink)" font-size="11">'+esc(m.label.slice(0,36))+'</text>');
            } else {
              var dir = x2 > x1 ? 1 : -1;
              out.push('<line x1="'+x1+'" y1="'+y+'" x2="'+(x2-dir*4)+'" y2="'+y+'" stroke="var(--accent)" stroke-width="1.5"'+dash+' marker-end="url(#arr)"/>');
              out.push('<text x="'+((x1+x2)/2)+'" y="'+(y-6)+'" text-anchor="middle" fill="var(--ink)" font-size="11">'+esc(m.label.slice(0,38))+'</text>');
            }
          });
          out.push('</svg>');
          wrap.innerHTML = out.join('');
          return true;
        }
        // Flowchart / Graph / State renderer
        var nodes = {}, nodeList = [], edges = [];
        function ensureNode(raw){
          raw = raw.trim().replace(/;$/, '');
          if (!raw) return null;
          var m = raw.match(/^([A-Za-z0-9_.-]+)\s*(?:\[\((.*?)\)\]|\(\((.*?)\)\)|\{\{(.*?)\}\}|\[(.*?)\]|\((.*?)\)|\{(.*?)\})?$/);
          var id = m ? m[1] : raw.replace(/[^A-Za-z0-9_.-]/g, '_');
          var label = (m && (m[2]||m[3]||m[4]||m[5]||m[6]||m[7])) || id;
          label = label.replace(/^["']|["']$/g, '').trim() || id;
          var shape = (m && m[7]) ? 'diamond' : ((m && (m[3]||m[6])) ? 'round' : 'rect');
          if (!nodes[id]) { nodes[id] = {id:id, label:label, shape:shape, level:0}; nodeList.push(nodes[id]); }
          else if (label !== id) { nodes[id].label = label; }
          return nodes[id];
        }
        for (var j = 1; j < lines.length; j++) {
          var ln = lines[j];
          if (/^(subgraph|end|classDef|class|style|linkStyle|click)\b/i.test(ln)) continue;
          var em = ln.match(/^(.+?)\s*(?:-->|==>|-.->|---)\s*(?:\|([^|]+)\|\s*)?(.+)$/);
          if (em) {
            var a = ensureNode(em[1]), b = ensureNode(em[3]);
            if (a && b) edges.push({from:a.id, to:b.id, label:(em[2]||'').trim()});
          } else {
            ensureNode(ln);
          }
        }
        if (!nodeList.length) return false;
        // Topological layering
        for (var pass = 0; pass < nodeList.length; pass++) {
          edges.forEach(function(e){
            if (nodes[e.to].level <= nodes[e.from].level && nodes[e.from].level < 12) {
              nodes[e.to].level = nodes[e.from].level + 1;
            }
          });
        }
        var layers = {};
        nodeList.forEach(function(n){ (layers[n.level] = layers[n.level] || []).push(n); });
        var horiz = /\b(LR|RL)\b/i.test(lines[0]);
        var maxLvl = 0, maxCols = 1;
        Object.keys(layers).forEach(function(k){ maxLvl = Math.max(maxLvl, Number(k)); maxCols = Math.max(maxCols, layers[k].length); });
        var boxW = 148, boxH = 42, gapX = 54, gapY = 58, pad = 28;
        Object.keys(layers).forEach(function(k){
          var lvl = Number(k), arr = layers[k];
          arr.forEach(function(n, idx){
            if (horiz) { n.x = pad + lvl*(boxW+gapX); n.y = pad + idx*(boxH+gapY); }
            else { n.x = pad + idx*(boxW+gapX); n.y = pad + lvl*(boxH+gapY); }
          });
        });
        var svgW = horiz ? pad*2 + (maxLvl+1)*boxW + maxLvl*gapX : Math.max(360, pad*2 + maxCols*boxW + (maxCols-1)*gapX);
        var svgH = horiz ? Math.max(220, pad*2 + maxCols*boxH + (maxCols-1)*gapY) : pad*2 + (maxLvl+1)*boxH + maxLvl*gapY;
        var svg = ['<svg xmlns="http://www.w3.org/2000/svg" width="'+svgW+'" height="'+svgH+'" viewBox="0 0 '+svgW+' '+svgH+'">'];
        svg.push('<defs><marker id="farr" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto"><path d="M 0 1 L 10 5 L 0 9 z" fill="var(--accent)"/></marker></defs>');
        edges.forEach(function(e){
          var s = nodes[e.from], t = nodes[e.to];
          var x1 = horiz ? s.x+boxW : s.x+boxW/2, y1 = horiz ? s.y+boxH/2 : s.y+boxH;
          var x2 = horiz ? t.x : t.x+boxW/2, y2 = horiz ? t.y+boxH/2 : t.y;
          var mx = (x1+x2)/2, my = (y1+y2)/2;
          svg.push('<path d="M '+x1+' '+y1+' Q '+mx+' '+y1+' '+x2+' '+y2+'" fill="none" stroke="var(--accent)" stroke-width="1.5" marker-end="url(#farr)"/>');
          if (e.label) svg.push('<text x="'+mx+'" y="'+(my-4)+'" text-anchor="middle" fill="var(--muted)" font-size="10.5">'+esc(e.label.slice(0,24))+'</text>');
        });
        nodeList.forEach(function(n){
          var rx = n.shape === 'round' ? 20 : 8;
          svg.push('<rect x="'+n.x+'" y="'+n.y+'" width="'+boxW+'" height="'+boxH+'" rx="'+rx+'" fill="var(--node)" stroke="var(--border)" stroke-width="1.3"/>');
          svg.push('<text x="'+(n.x+boxW/2)+'" y="'+(n.y+boxH/2+4)+'" text-anchor="middle" fill="var(--ink)" font-size="12" font-weight="500">'+esc(n.label.slice(0,20))+'</text>');
        });
        svg.push('</svg>');
        wrap.innerHTML = svg.join('');
        return true;
      }

      function renderDrawIOOffline(src){
        try {
          var doc = new DOMParser().parseFromString(src, 'text/xml');
          var cells = Array.prototype.slice.call(doc.querySelectorAll('mxCell'));
          var verts = {}, vList = [], edges = [];
          cells.forEach(function(c){
            var id = c.getAttribute('id') || '';
            if (c.getAttribute('vertex') === '1') {
              var g = c.querySelector('mxGeometry');
              var x = g ? Number(g.getAttribute('x')||0) : 0;
              var y = g ? Number(g.getAttribute('y')||0) : 0;
              var w = g ? Math.max(60, Number(g.getAttribute('width')||120)) : 120;
              var h = g ? Math.max(32, Number(g.getAttribute('height')||44)) : 44;
              var val = (c.getAttribute('value')||'').replace(/<[^>]+>/g, ' ').trim() || id;
              verts[id] = {id:id, x:x, y:y, w:w, h:h, label:val};
              vList.push(verts[id]);
            } else if (c.getAttribute('edge') === '1') {
              edges.push({source:c.getAttribute('source'), target:c.getAttribute('target'), label:(c.getAttribute('value')||'').replace(/<[^>]+>/g,' ').trim()});
            }
          });
          if (!vList.length) return false;
          var minX = Infinity, minY = Infinity, maxX = -Infinity, maxY = -Infinity;
          vList.forEach(function(v){ minX = Math.min(minX, v.x); minY = Math.min(minY, v.y); maxX = Math.max(maxX, v.x+v.w); maxY = Math.max(maxY, v.y+v.h); });
          var pad = 28, W = Math.max(320, maxX-minX+pad*2), H = Math.max(200, maxY-minY+pad*2);
          var out = ['<svg xmlns="http://www.w3.org/2000/svg" width="'+W+'" height="'+H+'" viewBox="0 0 '+W+' '+H+'">'];
          out.push('<defs><marker id="darr" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto"><path d="M 0 1 L 10 5 L 0 9 z" fill="var(--accent)"/></marker></defs>');
          edges.forEach(function(e){
            var s = verts[e.source], t = verts[e.target];
            if (!s || !t) return;
            var x1 = s.x-minX+pad+s.w/2, y1 = s.y-minY+pad+s.h/2;
            var x2 = t.x-minX+pad+t.w/2, y2 = t.y-minY+pad+t.h/2;
            out.push('<line x1="'+x1+'" y1="'+y1+'" x2="'+x2+'" y2="'+y2+'" stroke="var(--accent)" stroke-width="1.5" marker-end="url(#darr)"/>');
          });
          vList.forEach(function(v){
            var vx = v.x-minX+pad, vy = v.y-minY+pad;
            out.push('<rect x="'+vx+'" y="'+vy+'" width="'+v.w+'" height="'+v.h+'" rx="8" fill="var(--node)" stroke="var(--border)" stroke-width="1.3"/>');
            out.push('<text x="'+(vx+v.w/2)+'" y="'+(vy+v.h/2+4)+'" text-anchor="middle" fill="var(--ink)" font-size="12">'+esc(v.label.slice(0,24))+'</text>');
          });
          out.push('</svg>');
          wrap.innerHTML = out.join('');
          return true;
        } catch (_) { return false; }
      }

      function renderExcalidrawOffline(src){
        try {
          var data = JSON.parse(src);
          var els = (data && Array.isArray(data.elements) ? data.elements : Array.isArray(data) ? data : []).filter(function(e){ return e && !e.isDeleted; });
          if (!els.length) return false;
          var minX = Infinity, minY = Infinity, maxX = -Infinity, maxY = -Infinity;
          els.forEach(function(e){
            var x = Number(e.x||0), y = Number(e.y||0), w = Number(e.width||80), h = Number(e.height||40);
            minX = Math.min(minX, x); minY = Math.min(minY, y); maxX = Math.max(maxX, x+Math.abs(w)); maxY = Math.max(maxY, y+Math.abs(h));
          });
          var pad = 28, W = Math.max(320, maxX-minX+pad*2), H = Math.max(200, maxY-minY+pad*2);
          var out = ['<svg xmlns="http://www.w3.org/2000/svg" width="'+W+'" height="'+H+'" viewBox="0 0 '+W+' '+H+'">'];
          els.forEach(function(e){
            var x = Number(e.x||0)-minX+pad, y = Number(e.y||0)-minY+pad, w = Math.max(4, Math.abs(Number(e.width||0))), h = Math.max(4, Math.abs(Number(e.height||0)));
            var stroke = e.strokeColor || 'var(--ink)';
            var fill = (e.backgroundColor && e.backgroundColor !== 'transparent') ? e.backgroundColor : 'none';
            if (e.type === 'ellipse') out.push('<ellipse cx="'+(x+w/2)+'" cy="'+(y+h/2)+'" rx="'+(w/2)+'" ry="'+(h/2)+'" fill="'+esc(fill)+'" stroke="'+esc(stroke)+'" stroke-width="1.5"/>');
            else if (e.type === 'diamond') out.push('<polygon points="'+(x+w/2)+','+y+' '+(x+w)+','+(y+h/2)+' '+(x+w/2)+','+(y+h)+' '+x+','+(y+h/2)+'" fill="'+esc(fill)+'" stroke="'+esc(stroke)+'" stroke-width="1.5"/>');
            else if (e.type === 'text') out.push('<text x="'+x+'" y="'+(y+16)+'" fill="'+esc(stroke)+'" font-size="'+Number(e.fontSize||14)+'">'+esc(e.text||'')+'</text>');
            else if ((e.type === 'arrow' || e.type === 'line') && Array.isArray(e.points) && e.points.length >= 2) {
              var pts = e.points.map(function(p){ return (x+Number(p[0]||0))+','+(y+Number(p[1]||0)); }).join(' ');
              out.push('<polyline points="'+pts+'" fill="none" stroke="'+esc(stroke)+'" stroke-width="1.5"/>');
            } else out.push('<rect x="'+x+'" y="'+y+'" width="'+w+'" height="'+h+'" rx="6" fill="'+esc(fill)+'" stroke="'+esc(stroke)+'" stroke-width="1.5"/>');
          });
          out.push('</svg>');
          wrap.innerHTML = out.join('');
          return true;
        } catch (_) { return false; }
      }

      var ok = false;
      if (KIND === 'mermaid') ok = renderMermaidOffline(CODE);
      else if (KIND === 'drawio') ok = renderDrawIOOffline(CODE);
      else if (KIND === 'excalidraw') ok = renderExcalidrawOffline(CODE);
      if (!ok) renderFallback();
    })();
  </script>
</body>
</html>`, safeTitle, kindBadge, safeTitle, kind, safeJSON)
}
