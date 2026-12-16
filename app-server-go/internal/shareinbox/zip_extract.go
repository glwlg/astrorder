package shareinbox

import (
	"archive/zip"
	"bytes"
	"html"
	"io"
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"astrorder.dev/app-server/internal/attachments"
)

const (
	maxZipEntries           = 40
	maxZipUncompressedTotal = 25 * 1024 * 1024
	maxZipSingleEntrySize   = 15 * 1024 * 1024
	maxExtractedTextBytes   = 256 * 1024
)

type extractedArchive struct {
	Text  string
	Files []IngestFile
}

var (
	htmlTagPattern    = regexp.MustCompile(`(?s)<(?:script|style)[^>]*>.*?</(?:script|style)>|<[^>]+>`)
	multiBlankPattern = regexp.MustCompile(`\n{3,}`)
)

func isZipPayload(name, mediaType string, data []byte) bool {
	if len(data) < 4 {
		return false
	}
	if !bytes.Equal(data[:4], []byte{'P', 'K', 0x03, 0x04}) {
		return false
	}
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(name)))
	// Avoid unpacking Office OpenXML archives (.docx/.xlsx/.pptx) as chat zips.
	switch ext {
	case ".docx", ".xlsx", ".pptx", ".odt", ".ods", ".odp", ".epub", ".jar", ".apk", ".msix":
		return false
	case ".zip":
		return true
	}
	mt := strings.ToLower(strings.TrimSpace(mediaType))
	return mt == "application/zip" || mt == "application/x-zip-compressed"
}

func inspectZipArchive(archiveName string, data []byte) extractedArchive {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return extractedArchive{}
	}
	var (
		textParts  []string
		outFiles   []IngestFile
		totalBytes int64
		count      int
	)
	for _, entry := range reader.File {
		if count >= maxZipEntries {
			break
		}
		if entry.FileInfo().IsDir() {
			continue
		}
		cleanRel := cleanZipEntryName(entry.Name)
		if cleanRel == "" {
			continue
		}
		base := path.Base(cleanRel)
		if strings.HasPrefix(base, ".") || strings.HasPrefix(cleanRel, "__MACOSX/") {
			continue
		}
		if entry.UncompressedSize64 > maxZipSingleEntrySize {
			continue
		}
		rc, err := entry.Open()
		if err != nil {
			continue
		}
		limit := maxZipSingleEntrySize
		if remaining := maxZipUncompressedTotal - totalBytes; remaining < int64(limit) {
			limit = int(remaining)
		}
		if limit <= 0 {
			_ = rc.Close()
			break
		}
		content, err := io.ReadAll(io.LimitReader(rc, int64(limit)+1))
		_ = rc.Close()
		if err != nil || int64(len(content)) > int64(limit) {
			continue
		}
		totalBytes += int64(len(content))
		count++

		ext := strings.ToLower(path.Ext(base))
		switch ext {
		case ".txt", ".md", ".markdown", ".csv", ".log":
			if decoded := decodeBestEffortText(content); decoded != "" {
				textParts = append(textParts, decoded)
			}
			// Keep small text/markdown transcripts in ExtractedText; still expose non-empty docs if named meaningfully.
		case ".html", ".htm":
			if decoded := stripHTMLToText(decodeBestEffortText(content)); decoded != "" {
				textParts = append(textParts, decoded)
			}
		case ".json":
			if decoded := decodeBestEffortText(content); decoded != "" && len(decoded) <= 32*1024 {
				textParts = append(textParts, decoded)
			}
		default:
			if len(content) == 0 {
				continue
			}
			mt := detectMediaType(base, "", content)
			outFiles = append(outFiles, IngestFile{
				Name:      base,
				MediaType: mt,
				Data:      content,
			})
		}
	}

	joined := strings.TrimSpace(strings.Join(textParts, "\n\n"))
	if len(joined) > maxExtractedTextBytes {
		joined = strings.TrimSpace(joined[:maxExtractedTextBytes])
	}
	return extractedArchive{
		Text:  joined,
		Files: outFiles,
	}
}

func cleanZipEntryName(raw string) string {
	normalized := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	normalized = strings.TrimPrefix(normalized, "/")
	cleaned := path.Clean(normalized)
	if cleaned == "." || cleaned == "" || strings.HasPrefix(cleaned, "../") || cleaned == ".." {
		return ""
	}
	return cleaned
}

func decodeBestEffortText(data []byte) string {
	if len(data) == 0 {
		return ""
	}
	// UTF-8 BOM
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		data = data[3:]
	}
	// UTF-16 LE BOM
	if bytes.HasPrefix(data, []byte{0xFF, 0xFE}) && len(data)%2 == 0 {
		return strings.TrimSpace(decodeUTF16(data[2:], true))
	}
	// UTF-16 BE BOM
	if bytes.HasPrefix(data, []byte{0xFE, 0xFF}) && len(data)%2 == 0 {
		return strings.TrimSpace(decodeUTF16(data[2:], false))
	}
	if utf8.Valid(data) {
		return strings.TrimSpace(strings.ReplaceAll(string(data), "\r\n", "\n"))
	}
	// Filter out invalid UTF-8 sequences gracefully so caller still receives readable text.
	return strings.TrimSpace(strings.ToValidUTF8(strings.ReplaceAll(string(data), "\r\n", "\n"), ""))
}

func decodeUTF16(b []byte, littleEndian bool) string {
	u16 := make([]uint16, len(b)/2)
	for i := range u16 {
		if littleEndian {
			u16[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
		} else {
			u16[i] = uint16(b[2*i])<<8 | uint16(b[2*i+1])
		}
	}
	return strings.ReplaceAll(string(utf16.Decode(u16)), "\r\n", "\n")
}

func stripHTMLToText(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	// Handle CF_HTML clipboard / WinRT HTML Format header wrapper if present.
	if idx := strings.Index(raw, "<!--StartFragment-->"); idx >= 0 {
		fragment := raw[idx+len("<!--StartFragment-->"):]
		if end := strings.Index(fragment, "<!--EndFragment-->"); end >= 0 {
			raw = fragment[:end]
		}
	}
	withBreaks := strings.NewReplacer(
		"<br>", "\n", "<br/>", "\n", "<br />", "\n",
		"</p>", "\n", "</div>", "\n", "</li>", "\n", "</tr>", "\n",
	).Replace(raw)
	stripped := htmlTagPattern.ReplaceAllString(withBreaks, "")
	unescaped := html.UnescapeString(stripped)
	lines := strings.Split(strings.ReplaceAll(unescaped, "\r\n", "\n"), "\n")
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		cleaned = append(cleaned, trimmed)
	}
	joined := strings.TrimSpace(strings.Join(cleaned, "\n"))
	return multiBlankPattern.ReplaceAllString(joined, "\n\n")
}

func detectMediaType(name, declared string, data []byte) string {
	// Trust actual raster image magic bytes before declared headers or filename
	// extensions: WeChat frequently packages PNG/WebP screenshots as .jpg files.
	if detected := attachments.SniffImageMediaType(data); detected != "" {
		return detected
	}
	declared = normalizeMime(declared)
	if declared != "" && declared != "application/octet-stream" {
		return declared
	}
	if ext := strings.ToLower(filepath.Ext(strings.TrimSpace(name))); ext != "" {
		switch ext {
		case ".png":
			return "image/png"
		case ".jpg", ".jpeg":
			return "image/jpeg"
		case ".gif":
			return "image/gif"
		case ".webp":
			return "image/webp"
		case ".bmp":
			return "image/bmp"
		case ".pdf":
			return "application/pdf"
		case ".txt":
			return "text/plain"
		case ".md", ".markdown":
			return "text/markdown"
		case ".json":
			return "application/json"
		case ".zip":
			return "application/zip"
		case ".docx":
			return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
		case ".xlsx":
			return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
		case ".pptx":
			return "application/vnd.openxmlformats-officedocument.presentationml.presentation"
		case ".csv":
			return "text/csv"
		}
		if byExt := normalizeMime(mime.TypeByExtension(ext)); byExt != "" {
			return byExt
		}
	}
	if len(data) > 0 {
		sniff := data
		if len(sniff) > 512 {
			sniff = sniff[:512]
		}
		if detected := normalizeMime(http.DetectContentType(sniff)); detected != "" {
			return detected
		}
	}
	return "application/octet-stream"
}

func normalizeMime(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	mt, _, err := mime.ParseMediaType(raw)
	if err != nil {
		if idx := strings.IndexByte(raw, ';'); idx >= 0 {
			raw = raw[:idx]
		}
		return strings.ToLower(strings.TrimSpace(raw))
	}
	return strings.ToLower(strings.TrimSpace(mt))
}

func isImageMediaType(mt string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(mt)), "image/")
}
