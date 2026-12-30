// Package attachments implements portable blob persistence and the attachment
// upload/download HTTP contracts. The blob root is always injected.
package attachments

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unicode"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/store"
)

const defaultMaxSize = 200 * 1024 * 1024

type Registration struct {
	Kind   string `json:"kind"`
	Method string `json:"method"`
	Path   string `json:"path"`
	Auth   string `json:"auth"`
	Owner  string `json:"owner"`
}

func Registrations() []Registration {
	return []Registration{
		{Kind: "http", Method: http.MethodPost, Path: "/api/v1/attachments", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/attachments/tags", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/attachments/{attachment_id}/tags", Auth: "browser", Owner: "go-app"},
		{Kind: "http", Method: http.MethodGet, Path: "/api/v1/attachments/{attachment_id}", Auth: "browser", Owner: "go-app"},
	}
}

type BrowserAuthorizer interface {
	AuthorizeBrowser(*http.Request) *auth.Error
}

type Store interface {
	AddAttachment(context.Context, map[string]any) (map[string]any, error)
	GetAttachment(context.Context, string) (map[string]any, error)
}

type Publisher interface {
	Publish(context.Context, string, map[string]any) error
}

type Options struct {
	Authorizer    BrowserAuthorizer
	Store         Store
	DecisionStore *store.Store
	HTTPClient    *http.Client
	Publisher     Publisher
	Root          string
	MaxSize       int64
	AllowedTypes  []string
}

type Handler struct {
	authorizer    BrowserAuthorizer
	store         Store
	decisionStore *store.Store
	httpClient    *http.Client
	publisher     Publisher
	root          string
	maxSize       int64
	allowed       map[string]bool
	tagsMu        sync.RWMutex
	tags          map[string]AttachmentTagRecord
	triageSem     chan struct{}
	transcoder    *audioTranscoder
}

func NewHandler(options Options) (http.Handler, error) {
	if strings.TrimSpace(options.Root) == "" {
		return nil, errors.New("attachment root is required")
	}
	root, err := filepath.Abs(filepath.Clean(options.Root))
	if err != nil {
		return nil, fmt.Errorf("resolve attachment root: %w", err)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, fmt.Errorf("create attachment root: %w", err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("inspect attachment root: %w", err)
	}
	maximum := options.MaxSize
	if maximum <= 0 {
		maximum = defaultMaxSize
	}
	allowed := make(map[string]bool, len(options.AllowedTypes))
	for _, item := range options.AllowedTypes {
		if normalized := normalizeMediaType(item); normalized != "" {
			allowed[normalized] = true
		}
	}
	if len(allowed) == 0 {
		return nil, errors.New("at least one attachment content type is required")
	}
	h := &Handler{
		authorizer:    options.Authorizer,
		store:         options.Store,
		decisionStore: options.DecisionStore,
		httpClient:    options.HTTPClient,
		publisher:     options.Publisher,
		root:          root,
		maxSize:       maximum,
		allowed:       allowed,
		tags:          make(map[string]AttachmentTagRecord, 32),
		triageSem:     make(chan struct{}, maxConcurrentTriage),
		transcoder:    newAudioTranscoder(filepath.Join(root, audioTranscodeCacheDirName)),
	}
	h.loadTagIndex()
	return h, nil
}

func (h *Handler) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	if h.authorizer == nil {
		writeError(response, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := h.authorizer.AuthorizeBrowser(request); failure != nil {
		writeError(response, failure.Status, failure.Detail)
		return
	}
	if h.store == nil {
		writeError(response, http.StatusServiceUnavailable, "Attachment store is not configured")
		return
	}
	var err error
	switch {
	case request.Method == http.MethodPost && request.URL.Path == "/api/v1/attachments":
		err = h.upload(response, request)
	case request.Method == http.MethodGet && request.URL.Path == "/api/v1/attachments/tags":
		err = h.handleListTags(response, request)
	case (request.Method == http.MethodGet || request.Method == http.MethodHead) && strings.HasPrefix(request.URL.Path, "/api/v1/attachments/"):
		sub := strings.TrimPrefix(request.URL.Path, "/api/v1/attachments/")
		if strings.HasSuffix(sub, "/tags") {
			if request.Method != http.MethodGet {
				writeError(response, http.StatusNotFound, "Not Found")
				return
			}
			id := strings.TrimSuffix(sub, "/tags")
			if id == "" || strings.Contains(id, "/") {
				writeError(response, http.StatusNotFound, "Not Found")
				return
			}
			err = h.handleGetTag(response, request, id)
		} else {
			if sub == "" || strings.Contains(sub, "/") {
				writeError(response, http.StatusNotFound, "Not Found")
				return
			}
			err = h.download(response, request, sub)
		}
	default:
		writeError(response, http.StatusNotFound, "Not Found")
		return
	}
	if err != nil {
		var attachmentError *Error
		if errors.As(err, &attachmentError) {
			writeError(response, attachmentError.Status, attachmentError.Detail)
		} else {
			writeError(response, http.StatusInternalServerError, "Internal server error")
		}
	}
}

type Error struct {
	Status int
	Detail string
	Err    error
}

func (e *Error) Error() string { return e.Detail }
func (e *Error) Unwrap() error { return e.Err }

func (h *Handler) upload(response http.ResponseWriter, request *http.Request) error {
	request.Body = http.MaxBytesReader(response, request.Body, h.maxSize+2*1024*1024)
	reader, err := request.MultipartReader()
	if err != nil {
		return &Error{Status: 400, Detail: "Invalid multipart upload", Err: err}
	}
	var sourcePath *string
	var fileName, mediaType string
	var temporary *os.File
	var temporaryName string
	var size int64
	defer func() {
		if temporary != nil {
			_ = temporary.Close()
		}
		if temporaryName != "" {
			_ = os.Remove(temporaryName)
		}
	}()
	for {
		part, nextErr := reader.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			return &Error{Status: 400, Detail: "Invalid multipart upload", Err: nextErr}
		}
		switch part.FormName() {
		case "source_path":
			value, readErr := io.ReadAll(io.LimitReader(part, 4097))
			part.Close()
			if readErr != nil || len(value) > 4096 || strings.ContainsAny(string(value), "\x00\r\n") {
				return &Error{Status: 400, Detail: "Attachment source path is invalid", Err: readErr}
			}
			clean := strings.TrimSpace(string(value))
			if clean != "" {
				sourcePath = &clean
			}
		case "file":
			if fileName != "" || part.FileName() == "" {
				part.Close()
				continue
			}
			fileName, err = safeName(part.FileName())
			if err != nil {
				part.Close()
				return err
			}
			mediaType = normalizeMediaType(part.Header.Get("Content-Type"))
			if mediaType == "" {
				mediaType = "application/octet-stream"
			}
			if !h.allowed[mediaType] {
				part.Close()
				return &Error{Status: 415, Detail: "Attachment content type is not allowed"}
			}
			temporary, err = os.CreateTemp(h.root, ".attachment-*.tmp")
			if err != nil {
				part.Close()
				return &Error{Status: 500, Detail: "Failed to store attachment", Err: err}
			}
			temporaryName = temporary.Name()
			size, err = copyLimited(request.Context(), temporary, part, h.maxSize)
			part.Close()
			if err != nil {
				return err
			}
			var header [18]byte
			if n, _ := temporary.ReadAt(header[:], 0); n > 0 {
				mediaType = h.resolveImageMediaType(mediaType, header[:n])
			}
		default:
			part.Close()
		}
	}
	if fileName == "" || temporary == nil {
		return &Error{Status: 400, Detail: "Attachment file is required"}
	}
	if sourcePath != nil {
		if baseAnyPath(*sourcePath) != fileName || !isAbsoluteAnyPath(*sourcePath) {
			return &Error{Status: 400, Detail: "Attachment source path is invalid"}
		}
	}
	id, err := randomHex(16)
	if err != nil {
		return err
	}
	storageID, err := randomHex(16)
	if err != nil {
		return err
	}
	storageName := storageID + ".blob"
	target := filepath.Join(h.root, storageName)
	published := false
	defer func() {
		if !published {
			_ = os.Remove(target)
		}
	}()
	if err := temporary.Sync(); err != nil {
		return &Error{Status: 500, Detail: "Failed to store attachment", Err: err}
	}
	if err := temporary.Close(); err != nil {
		return &Error{Status: 500, Detail: "Failed to store attachment", Err: err}
	}
	if err := os.Rename(temporaryName, target); err != nil {
		return &Error{Status: 500, Detail: "Failed to publish attachment", Err: err}
	}
	var storedSource any
	if sourcePath != nil {
		storedSource = *sourcePath
	}
	_, err = h.store.AddAttachment(request.Context(), map[string]any{
		"id": id, "name": fileName, "media_type": mediaType, "size": size,
		"storage_name": storageName, "source_path": storedSource,
	})
	if err != nil {
		return &Error{Status: 500, Detail: "Failed to persist attachment", Err: err}
	}
	// The row now owns this blob. Event publication failure must not remove
	// committed data and leave the attachment record pointing at a missing file.
	published = true
	if h.publisher != nil {
		if err := h.publisher.Publish(request.Context(), "attachment.created", map[string]any{"id": id, "name": fileName, "size": size}); err != nil {
			return &Error{Status: 500, Detail: "Attachment event could not be published", Err: err}
		}
	}
	h.scheduleImageTriage(id, fileName, mediaType, target)
	public := map[string]any{
		"id": id, "name": fileName, "media_type": mediaType,
		"url": "/api/v1/attachments/" + id,
	}
	writeJSON(response, http.StatusCreated, public)
	return nil
}

// SaveBytes persists an in-memory binary payload (such as a browser extension screenshot)
// into the attachment blob store and metadata table, returning its public descriptor.
func (h *Handler) SaveBytes(ctx context.Context, rawName, rawMediaType string, data []byte) (map[string]any, error) {
	if h == nil || h.store == nil {
		return nil, &Error{Status: 503, Detail: "Attachment store is not configured"}
	}
	if len(data) == 0 {
		return nil, &Error{Status: 400, Detail: "Attachment payload is empty"}
	}
	if int64(len(data)) > h.maxSize {
		return nil, &Error{Status: 413, Detail: "Attachment exceeds maximum size"}
	}
	fileName, err := safeName(rawName)
	if err != nil {
		return nil, err
	}
	mediaType := normalizeMediaType(rawMediaType)
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	mediaType = h.resolveImageMediaType(mediaType, data)
	if !h.allowed[mediaType] {
		return nil, &Error{Status: 415, Detail: "Attachment content type is not allowed"}
	}
	id, err := randomHex(16)
	if err != nil {
		return nil, err
	}
	storageID, err := randomHex(16)
	if err != nil {
		return nil, err
	}
	storageName := storageID + ".blob"
	target := filepath.Join(h.root, storageName)
	temporary, err := os.CreateTemp(h.root, ".attachment-*.tmp")
	if err != nil {
		return nil, &Error{Status: 500, Detail: "Failed to store attachment", Err: err}
	}
	temporaryName := temporary.Name()
	published := false
	defer func() {
		if temporary != nil {
			_ = temporary.Close()
		}
		if temporaryName != "" {
			_ = os.Remove(temporaryName)
		}
		if !published {
			_ = os.Remove(target)
		}
	}()
	if _, err := temporary.Write(data); err != nil {
		return nil, &Error{Status: 500, Detail: "Failed to store attachment", Err: err}
	}
	if err := temporary.Sync(); err != nil {
		return nil, &Error{Status: 500, Detail: "Failed to store attachment", Err: err}
	}
	if err := temporary.Close(); err != nil {
		return nil, &Error{Status: 500, Detail: "Failed to store attachment", Err: err}
	}
	temporary = nil
	if err := os.Rename(temporaryName, target); err != nil {
		return nil, &Error{Status: 500, Detail: "Failed to publish attachment", Err: err}
	}
	temporaryName = ""
	size := int64(len(data))
	_, err = h.store.AddAttachment(ctx, map[string]any{
		"id": id, "name": fileName, "media_type": mediaType, "size": size,
		"storage_name": storageName, "source_path": nil,
	})
	if err != nil {
		return nil, &Error{Status: 500, Detail: "Failed to persist attachment", Err: err}
	}
	published = true
	if h.publisher != nil {
		_ = h.publisher.Publish(ctx, "attachment.created", map[string]any{"id": id, "name": fileName, "size": size})
	}
	h.scheduleImageTriage(id, fileName, mediaType, target)
	return map[string]any{
		"id":         id,
		"name":       fileName,
		"media_type": mediaType,
		"size":       size,
		"url":        "/api/v1/attachments/" + id,
	}, nil
}

func (h *Handler) download(response http.ResponseWriter, request *http.Request, id string) error {
	record, err := h.store.GetAttachment(request.Context(), id)
	if err != nil {
		return &Error{Status: 500, Detail: "Failed to read attachment metadata", Err: err}
	}
	if record == nil {
		return &Error{Status: 404, Detail: "Attachment was not found"}
	}
	storageName := strings.TrimSpace(fmt.Sprint(record["storage_name"]))
	if !safeStorageName(storageName) {
		return &Error{Status: 404, Detail: "Attachment was not found"}
	}
	path := filepath.Join(h.root, storageName)
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || !samePath(filepath.Dir(canonical), h.root) {
		return &Error{Status: 404, Detail: "Attachment was not found", Err: err}
	}
	file, err := os.Open(canonical)
	if err != nil {
		if os.IsNotExist(err) {
			return &Error{Status: 404, Detail: "Attachment was not found", Err: err}
		}
		return &Error{Status: 500, Detail: "Failed to open attachment", Err: err}
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return &Error{Status: 404, Detail: "Attachment was not found", Err: err}
	}
	name := fmt.Sprint(record["name"])
	mediaType := normalizeMediaType(fmt.Sprint(record["media_type"]))
	if mediaType == "" || mediaType == "application/octet-stream" {
		if guessed := inferAttachmentMediaTypeByExt(name); guessed != "" {
			mediaType = guessed
		} else if mediaType == "" {
			mediaType = "application/octet-stream"
		}
	}
	if reqFormat := strings.ToLower(strings.TrimSpace(request.URL.Query().Get("format"))); reqFormat != "" {
		return h.serveTranscodedAudio(response, request, canonical, name, mediaType, info, file, reqFormat)
	}
	disposition := "attachment"
	if request.URL.Query().Get("download") != "1" && (strings.HasPrefix(mediaType, "video/") || strings.HasPrefix(mediaType, "audio/")) {
		disposition = "inline"
	}
	response.Header().Set("Content-Type", mediaType)
	response.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
	http.ServeContent(response, request, name, info.ModTime(), file)
	return nil
}

func inferAttachmentMediaTypeByExt(name string) string {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(name))) {
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mov":
		return "video/quicktime"
	case ".ogv":
		return "video/ogg"
	case ".mkv":
		return "video/x-matroska"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".ogg", ".oga":
		return "audio/ogg"
	case ".m4a":
		return "audio/mp4"
	default:
		return ""
	}
}

func isAbsoluteAnyPath(value string) bool {
	if filepath.IsAbs(value) || strings.HasPrefix(value, "/") {
		return true
	}
	return len(value) >= 3 && ((value[0] >= 'A' && value[0] <= 'Z') || (value[0] >= 'a' && value[0] <= 'z')) && value[1] == ':' && (value[2] == '\\' || value[2] == '/')
}

func baseAnyPath(value string) string {
	return filepath.Base(strings.ReplaceAll(value, `\`, "/"))
}

func safeName(filename string) (string, error) {
	if filename == "" || filename == "." || filename == ".." {
		return "", &Error{Status: 400, Detail: "Attachment filename is required"}
	}
	decodedFilename := filename
	if strings.Contains(filename, "%") {
		if decoded, err := url.PathUnescape(filename); err == nil {
			decodedFilename = decoded
		}
	}
	for _, candidate := range []string{filename, decodedFilename} {
		if strings.ContainsAny(candidate, `/\\`) || filepath.Base(candidate) != candidate || filepath.IsAbs(candidate) || (len(candidate) >= 2 && candidate[1] == ':') {
			return "", &Error{Status: 400, Detail: "Attachment filename must not contain a path"}
		}
	}
	for _, character := range filename {
		if unicode.IsControl(character) {
			return "", &Error{Status: 400, Detail: "Attachment filename contains control characters"}
		}
	}
	if len([]rune(filename)) > 256 {
		return "", &Error{Status: 400, Detail: "Attachment filename is too long"}
	}
	return decodedFilename, nil
}

func normalizeMediaType(value string) string {
	var normalized string
	if parsed, _, err := mime.ParseMediaType(value); err == nil {
		normalized = strings.ToLower(strings.TrimSpace(parsed))
	} else {
		normalized = strings.ToLower(strings.TrimSpace(strings.SplitN(value, ";", 2)[0]))
	}
	if normalized == "image/jpg" {
		return "image/jpeg"
	}
	return normalized
}

// SniffImageMediaType inspects the leading magic bytes of data and returns the
// true raster image MIME type when recognized, or "" otherwise. This prevents
// misnamed images (such as WeChat saving PNG screenshots with a .jpg suffix)
// from being declared with a mismatched MIME type to strict multimodal APIs.
func SniffImageMediaType(data []byte) string {
	switch {
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		return "image/png"
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return "image/jpeg"
	case len(data) >= 6 && (bytes.Equal(data[:6], []byte("GIF87a")) || bytes.Equal(data[:6], []byte("GIF89a"))):
		return "image/gif"
	case len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "image/webp"
	case len(data) >= 18 && data[0] == 'B' && data[1] == 'M' && data[6] == 0 && data[7] == 0 && data[8] == 0 && data[9] == 0:
		switch binary.LittleEndian.Uint32(data[14:18]) {
		case 12, 40, 52, 56, 64, 108, 124:
			return "image/bmp"
		}
	case len(data) >= 4 && ((data[0] == 'I' && data[1] == 'I' && data[2] == 0x2a && data[3] == 0x00) || (data[0] == 'M' && data[1] == 'M' && data[2] == 0x00 && data[3] == 0x2a)):
		return "image/tiff"
	case len(data) >= 12 && bytes.Equal(data[4:8], []byte("ftyp")):
		switch string(data[8:12]) {
		case "avif", "avis":
			return "image/avif"
		case "heic", "heix", "hevc", "hevx", "mif1", "msf1":
			return "image/heic"
		}
	}
	return ""
}

func (h *Handler) resolveImageMediaType(declared string, data []byte) string {
	if declared != "application/octet-stream" && !strings.HasPrefix(declared, "image/") {
		return declared
	}
	detected := SniffImageMediaType(data)
	if detected == "" {
		return declared
	}
	if h.allowed[detected] {
		return detected
	}
	if strings.HasPrefix(declared, "image/") && h.allowed["application/octet-stream"] {
		return "application/octet-stream"
	}
	return declared
}

func safeStorageName(value string) bool {
	return value != "" && filepath.Base(value) == value && !strings.ContainsAny(value, `/\`) && !strings.Contains(value, "..") && !filepath.IsAbs(value)
}

func copyLimited(ctx context.Context, destination io.Writer, source io.Reader, maximum int64) (int64, error) {
	buffer := make([]byte, 128*1024)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		remaining := maximum + 1 - total
		if remaining <= 0 {
			return total, tooLargeError(maximum)
		}
		length, readErr := source.Read(buffer[:min(int64(len(buffer)), remaining)])
		if length > 0 {
			total += int64(length)
			if total > maximum {
				return total, tooLargeError(maximum)
			}
			if _, err := destination.Write(buffer[:length]); err != nil {
				return total, &Error{Status: 500, Detail: "Failed to store attachment", Err: err}
			}
		}
		if errors.Is(readErr, io.EOF) {
			return total, nil
		}
		if readErr != nil {
			return total, &Error{Status: 400, Detail: "Failed to read attachment upload", Err: readErr}
		}
	}
}

func tooLargeError(maximum int64) *Error {
	if maximum >= 1024*1024 {
		return &Error{Status: 413, Detail: fmt.Sprintf("附件过大，超过单文件上限（%d MB）", maximum/(1024*1024))}
	}
	return &Error{Status: 413, Detail: "Attachment is too large"}
}

func randomHex(bytesLength int) (string, error) {
	value := make([]byte, bytesLength)
	if _, err := rand.Read(value); err != nil {
		return "", &Error{Status: 500, Detail: "Failed to allocate attachment identifier", Err: err}
	}
	return hex.EncodeToString(value), nil
}

func samePath(left, right string) bool {
	left, _ = filepath.Abs(filepath.Clean(left))
	right, _ = filepath.Abs(filepath.Clean(right))
	if runtime.GOOS == "windows" {
		return strings.EqualFold(left, right)
	}
	return left == right
}

func writeError(response http.ResponseWriter, status int, detail string) {
	writeJSON(response, status, map[string]string{"detail": detail})
}

func writeJSON(response http.ResponseWriter, status int, value any) {
	response.Header().Set("Content-Type", "application/json")
	response.WriteHeader(status)
	_ = json.NewEncoder(response).Encode(value)
}
