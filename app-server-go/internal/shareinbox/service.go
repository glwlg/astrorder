package shareinbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	maxStoredItems    = 50
	maxMultipartBytes = 256 << 20 // 256 MiB per share ingest
	maxSingleFileSize = 200 << 20 // 200 MiB per shared file
	maxTextFieldBytes = 512 * 1024
	shareNoticeTTL    = 60 * time.Second
)

type Service struct {
	root            string
	filesRoot       string
	indexPath       string
	tokenPath       string
	endpointPath    string
	installDir      string
	baseURL         string
	token           string
	authorizer      BrowserAuthorizer
	publisher       Publisher
	attachmentSaver AttachmentSaver
	resetWeChatFn   func() WeChatSelfHealResult

	mu           sync.RWMutex
	items        []ShareItem
	lastNotice   *ShareNotice
	lastNoticeAt time.Time
}

func Matches(_ string, reqPath string) bool {
	return reqPath == BasePath || strings.HasPrefix(reqPath, BasePath+"/")
}

func NewService(opts Options) (*Service, error) {
	stateDir := strings.TrimSpace(opts.StateDir)
	if stateDir == "" {
		return nil, errors.New("shareinbox state_dir is required")
	}
	root := filepath.Join(stateDir, "share-inbox")
	filesRoot := filepath.Join(root, "files")
	if err := os.MkdirAll(filesRoot, 0o700); err != nil {
		return nil, fmt.Errorf("create share-inbox directories: %w", err)
	}
	tokenPath := filepath.Join(root, "token")
	token, err := loadOrCreateToken(tokenPath)
	if err != nil {
		return nil, fmt.Errorf("init share-inbox token: %w", err)
	}
	s := &Service{
		root:            root,
		filesRoot:       filesRoot,
		indexPath:       filepath.Join(root, "items.json"),
		tokenPath:       tokenPath,
		endpointPath:    filepath.Join(root, "endpoint.json"),
		installDir:      strings.TrimSpace(opts.InstallDir),
		baseURL:         strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/"),
		token:           token,
		authorizer:      opts.Authorizer,
		publisher:       opts.Publisher,
		attachmentSaver: opts.AttachmentSaver,
		resetWeChatFn:   ResetWeChatShareSender,
	}
	s.loadLocked()
	_ = s.writeEndpointFile()
	return s, nil
}

func (s *Service) Token() string {
	return s.token
}

func (s *Service) EndpointFile() string {
	return s.endpointPath
}

func (s *Service) writeEndpointFile() error {
	baseURL := s.baseURL
	if baseURL == "" {
		baseURL = "http://127.0.0.1:30001"
	}
	info := EndpointInfo{
		URL:        baseURL,
		Token:      s.token,
		StateDir:   filepath.Dir(s.root),
		InstallDir: s.installDir,
	}
	if s.installDir != "" {
		candidate := filepath.Join(s.installDir, "Astrorder.exe")
		if _, err := os.Stat(candidate); err == nil {
			info.DesktopExe = candidate
		}
	}
	raw, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(s.endpointPath, append(raw, '\n'), 0o600)
}

func loadOrCreateToken(path string) (string, error) {
	if raw, err := os.ReadFile(path); err == nil {
		trimmed := strings.TrimSpace(string(raw))
		if len(trimmed) >= 32 {
			return trimmed, nil
		}
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(buf)
	if err := atomicWriteFile(path, []byte(tok+"\n"), 0o600); err != nil {
		return "", err
	}
	return tok, nil
}

func atomicWriteFile(target string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		// Chmod may be a no-op on Windows; ignore safely.
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		// Windows os.Rename fails if destination exists on older filesystems; remove and retry.
		_ = os.Remove(target)
		if err2 := os.Rename(tmpName, target); err2 != nil {
			return err2
		}
	}
	ok = true
	return nil
}

func (s *Service) loadLocked() {
	raw, err := os.ReadFile(s.indexPath)
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		s.items = []ShareItem{}
		return
	}
	var items []ShareItem
	if err := json.Unmarshal(raw, &items); err != nil {
		s.items = []ShareItem{}
		return
	}
	s.items = items
}

func (s *Service) persistLocked() error {
	raw, err := json.MarshalIndent(s.items, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(s.indexPath, append(raw, '\n'), 0o600)
}

func (s *Service) Ingest(ctx context.Context, payload IngestPayload) (ShareItem, error) {
	item, _, err := s.IngestWithNotice(ctx, payload)
	return item, err
}

func (s *Service) ActiveNotice() *ShareNotice {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.lastNotice == nil || time.Since(s.lastNoticeAt) > shareNoticeTTL {
		return nil
	}
	cp := *s.lastNotice
	if len(s.lastNotice.KilledPIDs) > 0 {
		cp.KilledPIDs = append([]uint32(nil), s.lastNotice.KilledPIDs...)
	}
	return &cp
}

func (s *Service) recordWeChatSelfHealNotice(ctx context.Context, payload IngestPayload) (*ShareNotice, error) {
	noticeID, err := randomHex(12)
	if err != nil {
		return nil, err
	}
	killedPIDs := append([]uint32(nil), payload.WeChatKilledPIDs...)
	if !payload.WeChatSelfHealed {
		resetFn := s.resetWeChatFn
		if resetFn == nil {
			resetFn = ResetWeChatShareSender
		}
		res := resetFn()
		killedPIDs = append([]uint32(nil), res.KilledPIDs...)
	}

	repaired := len(killedPIDs) > 0
	title := "微信未导出实际聊天内容"
	message := "检测到微信本次发出了系统共享示例占位文本（未打包聊天记录）。请回到微信重试一次「转发到其他应用 → 星序」；若仍异常，请完全退出并重启电脑端微信。"
	if repaired {
		title = "已自动重置微信共享进程"
		message = "检测到微信共享占位目录已失效、未导出实际聊天内容。星序已自动重置卡死的微信 shareSender 进程，请回到微信重新点一次「转发到其他应用 → 星序」即可恢复。"
	}

	now := time.Now().UTC()
	notice := ShareNotice{
		ID:         noticeID,
		Kind:       "wechat_share_sender_reset",
		SourceApp:  "微信",
		Title:      title,
		Message:    message,
		Repaired:   repaired,
		KilledPIDs: killedPIDs,
		CreatedAt:  now.Format(time.RFC3339Nano),
	}

	s.mu.Lock()
	cp := notice
	s.lastNotice = &cp
	s.lastNoticeAt = now
	s.mu.Unlock()

	if s.publisher != nil {
		_ = s.publisher.Publish(ctx, "share_inbox.notice", map[string]any{
			"id":          notice.ID,
			"kind":        notice.Kind,
			"source_app":  notice.SourceApp,
			"title":       notice.Title,
			"message":     notice.Message,
			"repaired":    notice.Repaired,
			"killed_pids": notice.KilledPIDs,
			"created_at":  notice.CreatedAt,
			"notice":      notice,
		})
	}
	return &notice, nil
}

func (s *Service) IngestWithNotice(ctx context.Context, payload IngestPayload) (ShareItem, *ShareNotice, error) {
	if IsWeChatTransferTargetStub(payload.Title, payload.Description, payload.Text, payload.HTML, payload.URL, len(payload.Files)) {
		notice, err := s.recordWeChatSelfHealNotice(ctx, payload)
		if err != nil {
			return ShareItem{}, nil, err
		}
		return ShareItem{}, notice, nil
	}

	itemID, err := randomHex(12)
	if err != nil {
		return ShareItem{}, nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	sourceApp := strings.TrimSpace(payload.SourceApp)
	if sourceApp == "" {
		sourceApp = "系统共享"
	}
	text := truncateString(strings.TrimSpace(payload.Text), maxTextFieldBytes)
	htmlRaw := truncateString(strings.TrimSpace(payload.HTML), maxTextFieldBytes)
	urlVal := strings.TrimSpace(payload.URL)
	title := sanitizeShareTitle(payload.Title)
	desc := strings.TrimSpace(payload.Description)

	if text == "" && htmlRaw != "" {
		text = stripHTMLToText(htmlRaw)
	}

	itemDir := filepath.Join(s.filesRoot, itemID)
	var storedFiles []ShareFile
	var extractedTexts []string

	saveFile := func(f IngestFile, fromArchive bool, archiveName string) error {
		if len(f.Data) == 0 || int64(len(f.Data)) > maxSingleFileSize {
			return nil
		}
		if err := os.MkdirAll(itemDir, 0o700); err != nil {
			return err
		}
		fileID, err := randomHex(8)
		if err != nil {
			return err
		}
		cleanName := sanitizeFileName(f.Name)
		mt := detectMediaType(cleanName, f.MediaType, f.Data)
		storageName := fileID + "-" + cleanName
		target := filepath.Join(itemDir, storageName)
		if err := atomicWriteFile(target, f.Data, 0o600); err != nil {
			return err
		}
		storedFiles = append(storedFiles, ShareFile{
			ID:          fileID,
			Name:        cleanName,
			StorageName: storageName,
			MediaType:   mt,
			Size:        int64(len(f.Data)),
			IsImage:     isImageMediaType(mt),
			FromArchive: fromArchive,
			ArchiveName: archiveName,
			SourcePath:  strings.TrimSpace(f.SourcePath),
			URL:         fmt.Sprintf("%s/%s/file/%s", BasePath, itemID, fileID),
		})
		return nil
	}

	for _, f := range payload.Files {
		if err := saveFile(f, false, ""); err != nil {
			return ShareItem{}, nil, err
		}
		if isZipPayload(f.Name, f.MediaType, f.Data) {
			extracted := inspectZipArchive(f.Name, f.Data)
			if extracted.Text != "" {
				extractedTexts = append(extractedTexts, extracted.Text)
			}
			for _, inner := range extracted.Files {
				_ = saveFile(inner, true, sanitizeFileName(f.Name))
			}
		}
	}

	extractedText := truncateString(strings.TrimSpace(strings.Join(extractedTexts, "\n\n")), maxTextFieldBytes)
	if text == "" && urlVal == "" && extractedText == "" && len(storedFiles) == 0 && title == "" {
		return ShareItem{}, nil, errors.New("共享内容为空")
	}
	if storedFiles == nil {
		storedFiles = []ShareFile{}
	}

	item := ShareItem{
		ID:               itemID,
		SourceApp:        sourceApp,
		Title:            title,
		Description:      desc,
		Text:             text,
		URL:              urlVal,
		HTML:             htmlRaw,
		ExtractedText:    extractedText,
		Files:            storedFiles,
		AvailableFormats: payload.AvailableFormats,
		Status:           "pending",
		CreatedAt:        now,
		UpdatedAt:        now,
	}

	var pruneIDs []string
	s.mu.Lock()
	s.items = append([]ShareItem{item}, s.items...)
	if len(s.items) > maxStoredItems {
		for _, old := range s.items[maxStoredItems:] {
			pruneIDs = append(pruneIDs, old.ID)
		}
		s.items = s.items[:maxStoredItems]
	}
	err = s.persistLocked()
	s.mu.Unlock()
	if err != nil {
		return ShareItem{}, nil, err
	}
	for _, oldID := range pruneIDs {
		_ = os.RemoveAll(filepath.Join(s.filesRoot, oldID))
	}

	if s.publisher != nil {
		_ = s.publisher.Publish(ctx, "share_inbox.received", map[string]any{
			"id":          item.ID,
			"source_app":  item.SourceApp,
			"title":       item.Title,
			"has_text":    item.Text != "" || item.ExtractedText != "",
			"has_url":     item.URL != "",
			"file_count":  len(item.Files),
			"created_at":  item.CreatedAt,
			"item":        sanitizeItemForPublic(item),
		})
	}
	return sanitizeItemForPublic(item), nil, nil
}

func (s *Service) List(status string) []ShareItem {
	s.mu.RLock()
	defer s.mu.RUnlock()
	wantStatus := strings.ToLower(strings.TrimSpace(status))
	out := make([]ShareItem, 0, len(s.items))
	for _, item := range s.items {
		if wantStatus != "" && wantStatus != "all" && strings.ToLower(item.Status) != wantStatus {
			continue
		}
		out = append(out, sanitizeItemForPublic(item))
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].CreatedAt > out[j].CreatedAt
	})
	return out
}

func (s *Service) Get(id string) (ShareItem, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, item := range s.items {
		if item.ID == id {
			return sanitizeItemForPublic(item), true
		}
	}
	return ShareItem{}, false
}

func (s *Service) Dismiss(id, status, routedTarget string) (ShareItem, bool, error) {
	if status != "routed" && status != "dismissed" {
		status = "dismissed"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.items {
		if s.items[i].ID == id {
			s.items[i].Status = status
			if routedTarget != "" {
				s.items[i].RoutedTarget = routedTarget
			}
			s.items[i].UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
			if err := s.persistLocked(); err != nil {
				return ShareItem{}, true, err
			}
			return sanitizeItemForPublic(s.items[i]), true, nil
		}
	}
	return ShareItem{}, false, nil
}

func (s *Service) Delete(id string) (bool, error) {
	s.mu.Lock()
	found := false
	for i := range s.items {
		if s.items[i].ID == id {
			s.items = append(s.items[:i], s.items[i+1:]...)
			found = true
			break
		}
	}
	var err error
	if found {
		err = s.persistLocked()
	}
	s.mu.Unlock()
	if found {
		_ = os.RemoveAll(filepath.Join(s.filesRoot, id))
	}
	return found, err
}

func (s *Service) ReadFile(itemID, fileID string) (ShareFile, []byte, error) {
	if !isSafeHexID(itemID) || !isSafeHexID(fileID) {
		return ShareFile{}, nil, os.ErrNotExist
	}
	s.mu.RLock()
	var matched *ShareFile
	for _, item := range s.items {
		if item.ID != itemID {
			continue
		}
		for _, f := range item.Files {
			if f.ID == fileID {
				copyFile := f
				matched = &copyFile
				break
			}
		}
		break
	}
	s.mu.RUnlock()
	if matched == nil || matched.StorageName == "" {
		return ShareFile{}, nil, os.ErrNotExist
	}
	full := filepath.Join(s.filesRoot, itemID, matched.StorageName)
	data, err := os.ReadFile(full)
	if err != nil {
		return ShareFile{}, nil, err
	}
	return *matched, data, nil
}

func (s *Service) PromoteAttachments(ctx context.Context, itemID string, fileIDs []string) ([]map[string]any, error) {
	if s.attachmentSaver == nil {
		return nil, errors.New("attachment store is not configured")
	}
	item, ok := s.Get(itemID)
	if !ok {
		return nil, os.ErrNotExist
	}
	want := map[string]bool{}
	for _, id := range fileIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			want[trimmed] = true
		}
	}
	var promoted []map[string]any
	for _, f := range item.Files {
		if len(want) > 0 && !want[f.ID] {
			continue
		}
		meta, data, err := s.ReadFile(itemID, f.ID)
		if err != nil {
			return nil, err
		}
		saved, err := s.attachmentSaver.SaveBytes(ctx, meta.Name, meta.MediaType, data)
		if err != nil {
			// Fallback to octet-stream if the file's detected MIME isn't explicitly whitelisted.
			saved, err = s.attachmentSaver.SaveBytes(ctx, meta.Name, "application/octet-stream", data)
			if err != nil {
				return nil, fmt.Errorf("upload %s: %w", meta.Name, err)
			}
		}
		promoted = append(promoted, saved)
	}
	if promoted == nil {
		promoted = []map[string]any{}
	}
	return promoted, nil
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, BasePath)
	rel = strings.TrimPrefix(rel, "/")

	// POST /api/v1/share-inbox/ingest accepts either loopback share token OR authenticated browser session.
	if rel == "ingest" && r.Method == http.MethodPost {
		if !s.authorizeIngest(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"detail": "无效的本机共享凭证"})
			return
		}
		s.handleIngest(w, r)
		return
	}

	if s.authorizer != nil {
		if authErr := s.authorizer.AuthorizeBrowser(r); authErr != nil {
			writeJSON(w, authErr.Status, map[string]any{"detail": authErr.Detail})
			return
		}
	}

	switch {
	case rel == "" && r.Method == http.MethodGet:
		status := r.URL.Query().Get("status")
		if status == "" {
			status = "pending"
		}
		items := s.List(status)
		resp := map[string]any{
			"ok":            true,
			"items":         items,
			"pending_count": len(s.List("pending")),
		}
		if notice := s.ActiveNotice(); notice != nil {
			resp["notice"] = notice
		}
		writeJSON(w, http.StatusOK, resp)
	case rel == "status" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"status": s.Status(r.Context()),
		})
	default:
		parts := strings.Split(rel, "/")
		if len(parts) == 0 || !isSafeHexID(parts[0]) {
			writeJSON(w, http.StatusNotFound, map[string]any{"detail": "share item not found"})
			return
		}
		itemID := parts[0]
		switch {
		case len(parts) == 1 && r.Method == http.MethodGet:
			item, ok := s.Get(itemID)
			if !ok {
				writeJSON(w, http.StatusNotFound, map[string]any{"detail": "share item not found"})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": item})
		case len(parts) == 1 && r.Method == http.MethodDelete:
			ok, err := s.Delete(itemID)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"detail": err.Error()})
				return
			}
			if !ok {
				writeJSON(w, http.StatusNotFound, map[string]any{"detail": "share item not found"})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_id": itemID})
		case len(parts) == 2 && parts[1] == "dismiss" && r.Method == http.MethodPost:
			var body struct {
				Status       string `json:"status"`
				RoutedTarget string `json:"routed_target"`
			}
			_ = json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&body)
			item, ok, err := s.Dismiss(itemID, body.Status, body.RoutedTarget)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"detail": err.Error()})
				return
			}
			if !ok {
				writeJSON(w, http.StatusNotFound, map[string]any{"detail": "share item not found"})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": item})
		case len(parts) == 2 && parts[1] == "promote-attachments" && r.Method == http.MethodPost:
			var body struct {
				FileIDs []string `json:"file_ids"`
			}
			_ = json.NewDecoder(io.LimitReader(r.Body, 32*1024)).Decode(&body)
			attachments, err := s.PromoteAttachments(r.Context(), itemID, body.FileIDs)
			if errors.Is(err, os.ErrNotExist) {
				writeJSON(w, http.StatusNotFound, map[string]any{"detail": "share item not found"})
				return
			}
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"detail": err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "attachments": attachments})
		case len(parts) == 3 && parts[1] == "file" && r.Method == http.MethodGet:
			meta, data, err := s.ReadFile(itemID, parts[2])
			if err != nil {
				writeJSON(w, http.StatusNotFound, map[string]any{"detail": "shared file not found"})
				return
			}
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Content-Type", meta.MediaType)
			w.Header().Set("Cache-Control", "private, max-age=300")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		default:
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"detail": "method not allowed"})
		}
	}
}

func (s *Service) authorizeIngest(r *http.Request) bool {
	provided := strings.TrimSpace(r.Header.Get(TokenHeaderName))
	if provided != "" && isLoopbackRemote(r.RemoteAddr) {
		if subtle.ConstantTimeCompare([]byte(provided), []byte(s.token)) == 1 {
			return true
		}
	}
	if s.authorizer == nil {
		return isLoopbackRemote(r.RemoteAddr)
	}
	return s.authorizer.AuthorizeBrowser(r) == nil
}

func (s *Service) handleIngest(w http.ResponseWriter, r *http.Request) {
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	var payload IngestPayload
	if strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, maxMultipartBytes)
		if err := r.ParseMultipartForm(16 << 20); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"detail": fmt.Sprintf("解析共享表单失败: %v", err)})
			return
		}
		defer func() {
			if r.MultipartForm != nil {
				_ = r.MultipartForm.RemoveAll()
			}
		}()
		payload.SourceApp = r.FormValue("source_app")
		payload.Title = r.FormValue("title")
		payload.Description = r.FormValue("description")
		payload.Text = r.FormValue("text")
		payload.URL = r.FormValue("url")
		payload.HTML = r.FormValue("html")
		if rawFormats := strings.TrimSpace(r.FormValue("available_formats")); rawFormats != "" {
			_ = json.Unmarshal([]byte(rawFormats), &payload.AvailableFormats)
		}
		if rawHealed := strings.ToLower(strings.TrimSpace(r.FormValue("wechat_self_healed"))); rawHealed == "1" || rawHealed == "true" {
			payload.WeChatSelfHealed = true
		}
		if rawPIDs := strings.TrimSpace(r.FormValue("wechat_killed_pids")); rawPIDs != "" {
			_ = json.Unmarshal([]byte(rawPIDs), &payload.WeChatKilledPIDs)
		}
		var sourcePaths []string
		if rawPaths := strings.TrimSpace(r.FormValue("file_source_paths")); rawPaths != "" {
			_ = json.Unmarshal([]byte(rawPaths), &sourcePaths)
		}
		if r.MultipartForm != nil {
			fileHeaders := r.MultipartForm.File["files"]
			fileHeaders = append(fileHeaders, r.MultipartForm.File["file"]...)
			for idx, fh := range fileHeaders {
				f, err := fh.Open()
				if err != nil {
					continue
				}
				data, err := io.ReadAll(io.LimitReader(f, maxSingleFileSize+1))
				_ = f.Close()
				if err != nil || int64(len(data)) > maxSingleFileSize {
					continue
				}
				srcPath := ""
				if idx < len(sourcePaths) {
					srcPath = sourcePaths[idx]
				}
				payload.Files = append(payload.Files, IngestFile{
					Name:       fh.Filename,
					MediaType:  fh.Header.Get("Content-Type"),
					SourcePath: srcPath,
					Data:       data,
				})
			}
		}
	} else {
		var body struct {
			SourceApp        string   `json:"source_app"`
			Title            string   `json:"title"`
			Description      string   `json:"description"`
			Text             string   `json:"text"`
			URL              string   `json:"url"`
			HTML             string   `json:"html"`
			AvailableFormats []string `json:"available_formats"`
			WeChatSelfHealed bool     `json:"wechat_self_healed"`
			WeChatKilledPIDs []uint32 `json:"wechat_killed_pids"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"detail": fmt.Sprintf("解析共享 JSON 失败: %v", err)})
			return
		}
		payload.SourceApp = body.SourceApp
		payload.Title = body.Title
		payload.Description = body.Description
		payload.Text = body.Text
		payload.URL = body.URL
		payload.HTML = body.HTML
		payload.AvailableFormats = body.AvailableFormats
		payload.WeChatSelfHealed = body.WeChatSelfHealed
		payload.WeChatKilledPIDs = body.WeChatKilledPIDs
	}

	item, notice, err := s.IngestWithNotice(r.Context(), payload)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"detail": err.Error()})
		return
	}
	if notice != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":       true,
			"repaired": notice.Repaired,
			"notice":   notice,
		})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "item": item})
}

func sanitizeShareTitle(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	switch lower {
	case "win32 transfertarget sample",
		"transfertarget sample",
		"win32 sharetarget sample",
		"sharetarget sample",
		"share target sample":
		return ""
	}
	return trimmed
}

func sanitizeItemForPublic(item ShareItem) ShareItem {
	out := item
	out.Title = sanitizeShareTitle(out.Title)
	out.Files = make([]ShareFile, len(item.Files))
	for i, f := range item.Files {
		f.StorageName = ""
		out.Files[i] = f
	}
	return out
}

func isLoopbackRemote(remoteAddr string) bool {
	host := strings.TrimSpace(remoteAddr)
	if host == "" {
		return false
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func isSafeHexID(value string) bool {
	if len(value) < 8 || len(value) > 64 {
		return false
	}
	for _, r := range value {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return false
		}
	}
	return true
}

func sanitizeFileName(raw string) string {
	name := strings.TrimSpace(filepath.Base(strings.ReplaceAll(raw, "\\", "/")))
	if name == "" || name == "." || name == ".." {
		return "shared-file.bin"
	}
	var b strings.Builder
	for _, r := range name {
		switch {
		case r < 0x20 || r == 0x7f || strings.ContainsRune(`<>:"/\|?*`, r):
			b.WriteByte('_')
		case unicode.IsSpace(r):
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	cleaned := strings.TrimSpace(b.String())
	if cleaned == "" || cleaned == "." || cleaned == ".." {
		return "shared-file.bin"
	}
	if len(cleaned) > 120 {
		ext := filepath.Ext(cleaned)
		if len(ext) > 16 {
			ext = ""
		}
		cleaned = cleaned[:120-len(ext)] + ext
	}
	return cleaned
}

func truncateString(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes]
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
