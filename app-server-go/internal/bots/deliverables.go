package bots

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"astrorder.dev/app-server/internal/targetfs"
)

const (
	// maxInboxDropUploadBytes caps a single multipart inbox upload request at 200 MiB.
	maxInboxDropUploadBytes int64 = 200 << 20
	// inboxDropMemoryLimit buffers up to 32 MiB in memory and spills larger files to temp files.
	inboxDropMemoryLimit int64 = 32 << 20
	// maxInboxFilenameRunes keeps sanitized file names compact across Windows & POSIX filesystems.
	maxInboxFilenameRunes = 160
	// defaultInboxListBatches bounds the recent batches listed by GET /api/v1/bots/{id}/inbox.
	defaultInboxListBatches = 30
	maxInboxListBatches     = 100
	maxDeliverablesCount    = 200
)

const (
	DeliverableKindVideo    = "video"
	DeliverableKindImage    = "image"
	DeliverableKindSubtitle = "subtitle"
	DeliverableKindDocument = "document"
	DeliverableKindArchive  = "archive"
	DeliverableKindOther    = "other"
)

var (
	jobIDMentionPattern     = regexp.MustCompile(`\b(job-\d{8}-\d{6}-[0-9a-fA-F]{4,16})\b`)
	deliverablePathPattern  = regexp.MustCompile("`([^`\r\n]{2,320})`")
	unsafeFilenameCharRunes = map[rune]struct{}{
		':': {}, '*': {}, '?': {}, '"': {}, '<': {}, '>': {}, '|': {},
	}
)

// InboxDropInput represents a streaming file upload to a Bot's inbox.
type InboxDropInput struct {
	Name   string
	Reader io.Reader
	Size   int64 // optional hint; actual written bytes are verified during streaming
}

// ValidateSafeSegment validates a single path segment (such as jobId or batch_id),
// strictly rejecting path traversal, path separators, NUL bytes, drive letters, and hidden dots.
func ValidateSafeSegment(raw string) (string, error) {
	seg := strings.TrimSpace(raw)
	if seg == "" {
		return "", fmt.Errorf("%w: 标识不能为空", ErrInvalid)
	}
	if len(seg) > 128 {
		return "", fmt.Errorf("%w: 标识长度超出限制", ErrInvalid)
	}
	if seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
		return "", fmt.Errorf("%w: 非法路径片段 %q", ErrInvalid, raw)
	}
	if strings.Contains(seg, "..") || strings.ContainsAny(seg, `/\:`) {
		return "", fmt.Errorf("%w: 路径片段不允许包含路径分隔符或遍历符号", ErrInvalid)
	}
	for _, r := range seg {
		if r == 0 || r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("%w: 路径片段包含非法控制字符", ErrInvalid)
		}
		if _, bad := unsafeFilenameCharRunes[r]; bad {
			return "", fmt.Errorf("%w: 路径片段包含不支持的字符", ErrInvalid)
		}
	}
	return seg, nil
}

// SanitizeInboxFilename validates and sanitizes a user-uploaded filename for writing
// directly under <bot.workspace>/inbox/<batch-id>/.
// Any explicit path-traversal attempt (e.g. "../", "..\\", "/..", "..", ".") or NUL byte
// is strictly rejected with ErrInvalid. Benign directory prefixes (like C:\fakepath\a.zip)
// and filesystem-unsafe characters are sanitized to a single clean basename.
func SanitizeInboxFilename(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("%w: 文件名不能为空", ErrInvalid)
	}
	for _, r := range trimmed {
		if r == 0 || r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("%w: 文件名包含非法控制字符", ErrInvalid)
		}
	}

	normalized := strings.ReplaceAll(trimmed, "\\", "/")
	for _, seg := range strings.Split(normalized, "/") {
		if seg == ".." {
			return "", fmt.Errorf("%w: 文件名包含非法路径遍历片段", ErrInvalid)
		}
	}
	if normalized == "." || normalized == ".." || strings.HasSuffix(normalized, "/.") || strings.HasSuffix(normalized, "/") {
		return "", fmt.Errorf("%w: 文件名不合法", ErrInvalid)
	}

	base := path.Base(normalized)
	if base == "" || base == "." || base == ".." || base == "/" {
		return "", fmt.Errorf("%w: 文件名不合法", ErrInvalid)
	}

	// Sanitize Windows/POSIX unsafe characters while keeping Unicode names and extensions intact.
	var b strings.Builder
	for _, r := range base {
		if _, bad := unsafeFilenameCharRunes[r]; bad || r == '/' || r == '\\' {
			b.WriteByte('_')
			continue
		}
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	clean := strings.TrimSpace(b.String())
	// Strip leading dots so uploads cannot create hidden dotfiles or "." / "..".
	clean = strings.TrimLeft(clean, ".")
	clean = strings.TrimRight(clean, ". ")
	if clean == "" || clean == "." || clean == ".." {
		return "", fmt.Errorf("%w: 文件名不合法", ErrInvalid)
	}

	clean = truncateFilenamePreserveExt(clean, maxInboxFilenameRunes)
	if strings.Contains(clean, "..") && (strings.HasPrefix(clean, "..") || strings.Contains(clean, "/") || strings.Contains(clean, "\\")) {
		return "", fmt.Errorf("%w: 文件名不合法", ErrInvalid)
	}
	return clean, nil
}

func truncateFilenamePreserveExt(name string, maxRunes int) string {
	runes := []rune(name)
	if len(runes) <= maxRunes {
		return name
	}
	ext := path.Ext(name)
	extRunes := []rune(ext)
	if len(extRunes) > 0 && len(extRunes) < maxRunes/2 {
		stemMax := maxRunes - len(extRunes)
		return strings.TrimRight(string(runes[:stemMax]), ". ") + ext
	}
	return strings.TrimRight(string(runes[:maxRunes]), ". ")
}

// ClassifyDeliverableKind classifies a filename into one of the 5 canonical deliverable kinds:
// video (.mp4/.mov/.webm), image (.jpg/.jpeg/.png/.webp), subtitle (.srt/.vtt),
// document (.md/.txt/.pdf/.json), or other.
func ClassifyDeliverableKind(name string) string {
	ext := strings.ToLower(path.Ext(strings.TrimSpace(name)))
	switch ext {
	case ".mp4", ".mov", ".webm", ".mkv", ".m4v":
		return DeliverableKindVideo
	case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".bmp", ".avif", ".svg":
		return DeliverableKindImage
	case ".srt", ".vtt", ".ass", ".ssa":
		return DeliverableKindSubtitle
	case ".md", ".markdown", ".txt", ".pdf", ".json", ".csv", ".yaml", ".yml", ".docx", ".doc", ".pptx", ".xlsx":
		return DeliverableKindDocument
	default:
		return DeliverableKindOther
	}
}

// ClassifyInboxKind classifies an inbox material file, additionally labeling archive packages
// (such as .zip/.tar/.gz/.7z/.rar) as "archive".
func ClassifyInboxKind(name string) string {
	ext := strings.ToLower(path.Ext(strings.TrimSpace(name)))
	switch ext {
	case ".zip", ".tar", ".gz", ".tgz", ".bz2", ".xz", ".7z", ".rar":
		return DeliverableKindArchive
	default:
		return ClassifyDeliverableKind(name)
	}
}

func detectDeliverableMime(name string) string {
	ext := strings.ToLower(path.Ext(strings.TrimSpace(name)))
	switch ext {
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".mov":
		return "video/quicktime"
	case ".webm":
		return "video/webm"
	case ".mkv":
		return "video/x-matroska"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".svg":
		return "image/svg+xml"
	case ".srt":
		return "application/x-subrip"
	case ".vtt":
		return "text/vtt"
	case ".md", ".markdown":
		return "text/markdown; charset=utf-8"
	case ".txt", ".ass", ".ssa", ".log":
		return "text/plain; charset=utf-8"
	case ".pdf":
		return "application/pdf"
	case ".json":
		return "application/json"
	case ".csv":
		return "text/csv; charset=utf-8"
	case ".yaml", ".yml":
		return "text/yaml; charset=utf-8"
	case ".zip":
		return "application/zip"
	case ".tar":
		return "application/x-tar"
	case ".gz", ".tgz":
		return "application/gzip"
	}
	if ext != "" {
		if detected := mime.TypeByExtension(ext); detected != "" {
			return detected
		}
	}
	return "application/octet-stream"
}

func deliverableKindRank(kind string) int {
	switch kind {
	case DeliverableKindVideo:
		return 0
	case DeliverableKindImage:
		return 1
	case DeliverableKindSubtitle:
		return 2
	case DeliverableKindDocument:
		return 3
	default:
		return 4
	}
}

func buildFilesRawURL(absPath, connectionID, sessionID string) string {
	q := url.Values{}
	q.Set("path", absPath)
	if cid := normalizeConnectionID(connectionID); cid != "" {
		q.Set("connection_id", cid)
	}
	if sid := strings.TrimSpace(sessionID); sid != "" {
		q.Set("session_id", sid)
	}
	return "/api/v1/files/raw?" + q.Encode()
}

type boundedCountingReader struct {
	r         io.Reader
	limit     int64
	readBytes int64
	exceeded  bool
}

func (b *boundedCountingReader) Read(p []byte) (int, error) {
	if b.exceeded {
		return 0, fmt.Errorf("%w: 上传文件超过大小上限（%d MB）", ErrInvalid, b.limit/(1<<20))
	}
	rem := (b.limit + 1) - b.readBytes
	if rem <= 0 {
		b.exceeded = true
		return 0, fmt.Errorf("%w: 上传文件超过大小上限（%d MB）", ErrInvalid, b.limit/(1<<20))
	}
	if int64(len(p)) > rem {
		p = p[:rem]
	}
	n, err := b.r.Read(p)
	b.readBytes += int64(n)
	if b.readBytes > b.limit {
		b.exceeded = true
		return 0, fmt.Errorf("%w: 上传文件超过大小上限（%d MB）", ErrInvalid, b.limit/(1<<20))
	}
	return n, err
}

func rawMultipartFilename(fh *multipart.FileHeader) string {
	if fh == nil {
		return ""
	}
	if disp := fh.Header.Get("Content-Disposition"); strings.TrimSpace(disp) != "" {
		if _, params, err := mime.ParseMediaType(disp); err == nil {
			if raw := strings.TrimSpace(params["filename"]); raw != "" {
				return raw
			}
		}
	}
	return fh.Filename
}

// StageInboxDrop streams one or more uploaded material files directly into
// <bot.workspace>/inbox/<batch-id>/<filename> via targetfs (local Windows, WSL, or SSH).
func (s *Service) StageInboxDrop(ctx context.Context, bot BotProfile, rawBatchID string, inputs []InboxDropInput) (*InboxUploadResponse, error) {
	if len(inputs) == 0 {
		return nil, fmt.Errorf("%w: 请至少选择一个要投递的素材文件", ErrInvalid)
	}

	var batchID string
	if strings.TrimSpace(rawBatchID) != "" {
		validBatch, err := ValidateSafeSegment(rawBatchID)
		if err != nil {
			return nil, fmt.Errorf("%w: 无效的 batch_id", ErrInvalid)
		}
		batchID = validBatch
	} else {
		batchID = fmt.Sprintf("drop-%s-%s", time.Now().UTC().Format("20060102-150405"), randomHex(2))
	}

	// Validate and sanitize every filename and verify each stream is non-empty
	// BEFORE creating directories or writing files (prevents empty orphan batch dirs
	// and silent 0-byte uploads).
	sanitizedNames := make([]string, len(inputs))
	streamReaders := make([]io.Reader, len(inputs))
	usedNames := make(map[string]int, len(inputs))
	for i, in := range inputs {
		safe, err := SanitizeInboxFilename(in.Name)
		if err != nil {
			return nil, err
		}
		if in.Reader == nil {
			return nil, fmt.Errorf("%w: 文件流为空", ErrInvalid)
		}
		var probe [1]byte
		n, readErr := io.ReadFull(in.Reader, probe[:])
		if n == 0 && (errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF)) {
			return nil, fmt.Errorf("%w: 文件 %q 内容为空，无法投递", ErrInvalid, safe)
		}
		if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
			return nil, fmt.Errorf("read upload %q: %w", safe, readErr)
		}
		sanitizedNames[i] = dedupeFileName(safe, usedNames)
		streamReaders[i] = io.MultiReader(bytes.NewReader(probe[:n]), in.Reader)
	}

	botResolved, err := resolveBotFS(ctx, s.options.Resolver, bot.ConnectionID, bot.Workspace)
	if err != nil {
		return nil, fmt.Errorf("resolve bot workspace: %w", err)
	}
	batchDir, err := ensureTargetDir(ctx, botResolved.FileSystem, bot.ConnectionID, botResolved.Workspace, "inbox", batchID)
	if err != nil {
		return nil, err
	}

	items := make([]InboxUploadItem, 0, len(inputs))
	var cumulative int64
	for i := range inputs {
		safeName := sanitizedNames[i]
		dstPath := joinTargetPath(bot.ConnectionID, batchDir, safeName)

		// Defense-in-depth: confirm destination path stays strictly inside batchDir.
		normBatch := strings.TrimRight(strings.ReplaceAll(batchDir, "\\", "/"), "/")
		normDst := strings.ReplaceAll(dstPath, "\\", "/")
		if path.Dir(normDst) != normBatch {
			return nil, fmt.Errorf("%w: 目标文件路径越界", ErrInvalid)
		}

		remaining := maxInboxDropUploadBytes - cumulative
		if remaining <= 0 {
			return nil, fmt.Errorf("%w: 单次投递总大小超过 200MB 上限", ErrInvalid)
		}
		cr := &boundedCountingReader{r: streamReaders[i], limit: remaining}
		info, writeErr := botResolved.FileSystem.WriteAtomic(ctx, dstPath, cr, 0o644)
		if writeErr != nil {
			if errors.Is(writeErr, ErrInvalid) {
				return nil, writeErr
			}
			return nil, fmt.Errorf("upload %q to bot inbox: %w", safeName, writeErr)
		}
		written := cr.readBytes
		if written == 0 && info.Size > 0 {
			written = info.Size
		}
		cumulative += written

		absPath := dstPath
		if strings.TrimSpace(info.Path) != "" {
			absPath = info.Path
		}
		relPath := path.Join("inbox", batchID, safeName)
		items = append(items, InboxUploadItem{
			BatchID:      batchID,
			RelativePath: relPath,
			AbsPath:      absPath,
			Name:         safeName,
			Size:         written,
			Kind:         ClassifyInboxKind(safeName),
		})
	}

	first := items[0]
	return &InboxUploadResponse{
		OK:           true,
		BatchID:      first.BatchID,
		RelativePath: first.RelativePath,
		AbsPath:      first.AbsPath,
		Name:         first.Name,
		Size:         first.Size,
		Kind:         first.Kind,
		Items:        items,
	}, nil
}

// ListInboxMaterials inspects <bot.workspace>/inbox/ via targetfs and returns recent staged batches and files.
func (s *Service) ListInboxMaterials(ctx context.Context, bot BotProfile, limit int) (*BotInboxListResponse, error) {
	if limit <= 0 {
		limit = defaultInboxListBatches
	}
	if limit > maxInboxListBatches {
		limit = maxInboxListBatches
	}

	botResolved, err := resolveBotFS(ctx, s.options.Resolver, bot.ConnectionID, bot.Workspace)
	if err != nil {
		return nil, fmt.Errorf("resolve bot workspace: %w", err)
	}
	inboxDir := joinTargetPath(bot.ConnectionID, botResolved.Workspace, "inbox")
	resp := &BotInboxListResponse{
		BotID:    bot.ID,
		InboxDir: inboxDir,
		Batches:  []InboxBatch{},
		Items:    []InboxFileEntry{},
	}

	listed, err := botResolved.FileSystem.List(ctx, targetfs.ListRequest{Path: inboxDir, Depth: 3})
	if err != nil {
		// Missing inbox/ folder simply means nothing has been staged yet.
		return resp, nil
	}

	var rootFiles []InboxFileEntry
	var rootSize int64
	batches := make([]InboxBatch, 0, len(listed.Items))

	for _, entry := range listed.Items {
		if strings.HasPrefix(entry.Name, ".") {
			continue
		}
		if !entry.IsDir {
			relPath := path.Join("inbox", entry.Name)
			fileEntry := InboxFileEntry{
				BatchID:      "",
				Name:         entry.Name,
				RelativePath: relPath,
				AbsPath:      entry.Path,
				Size:         entry.Size,
				Kind:         ClassifyInboxKind(entry.Name),
				Mime:         detectDeliverableMime(entry.Name),
				RawURL:       buildFilesRawURL(entry.Path, bot.ConnectionID, ""),
			}
			rootFiles = append(rootFiles, fileEntry)
			rootSize += entry.Size
			continue
		}

		batchID := entry.Name
		var files []InboxFileEntry
		var totalSize int64
		var collect func(relPrefix string, entries []targetfs.Entry)
		collect = func(relPrefix string, entries []targetfs.Entry) {
			for _, child := range entries {
				if strings.HasPrefix(child.Name, ".") {
					continue
				}
				childRel := path.Join(relPrefix, child.Name)
				if child.IsDir {
					if child.Children != nil {
						collect(childRel, *child.Children)
					}
					continue
				}
				files = append(files, InboxFileEntry{
					BatchID:      batchID,
					Name:         child.Name,
					RelativePath: childRel,
					AbsPath:      child.Path,
					Size:         child.Size,
					Kind:         ClassifyInboxKind(child.Name),
					Mime:         detectDeliverableMime(child.Name),
					RawURL:       buildFilesRawURL(child.Path, bot.ConnectionID, ""),
				})
				totalSize += child.Size
			}
		}
		if entry.Children != nil {
			collect(path.Join("inbox", batchID), *entry.Children)
		}
		if len(files) == 0 {
			continue
		}
		sort.Slice(files, func(i, j int) bool {
			return strings.ToLower(files[i].RelativePath) < strings.ToLower(files[j].RelativePath)
		})

		modTime := ""
		if info, statErr := botResolved.FileSystem.Stat(ctx, entry.Path); statErr == nil && !info.ModTime.IsZero() {
			modTime = info.ModTime.UTC().Format(time.RFC3339)
		}
		batches = append(batches, InboxBatch{
			BatchID:      batchID,
			RelativePath: path.Join("inbox", batchID),
			AbsPath:      entry.Path,
			FileCount:    len(files),
			TotalSize:    totalSize,
			ModTime:      modTime,
			Files:        files,
		})
	}

	sort.Slice(batches, func(i, j int) bool {
		if batches[i].ModTime != batches[j].ModTime {
			return batches[i].ModTime > batches[j].ModTime
		}
		return batches[i].BatchID > batches[j].BatchID
	})

	if len(rootFiles) > 0 {
		sort.Slice(rootFiles, func(i, j int) bool {
			return strings.ToLower(rootFiles[i].Name) < strings.ToLower(rootFiles[j].Name)
		})
		rootBatch := InboxBatch{
			BatchID:      "",
			RelativePath: "inbox",
			AbsPath:      inboxDir,
			FileCount:    len(rootFiles),
			TotalSize:    rootSize,
			Files:        rootFiles,
		}
		batches = append([]InboxBatch{rootBatch}, batches...)
	}

	if len(batches) > limit {
		batches = batches[:limit]
	}

	flat := make([]InboxFileEntry, 0, len(batches)*2)
	for _, b := range batches {
		flat = append(flat, b.Files...)
	}
	resp.Batches = batches
	resp.Items = flat
	return resp, nil
}

// ListJobDeliverables inspects <bot.workspace>/output/<jobId>/ via targetfs and classifies all deliverables.
// When output/<jobId>/ does not exist and sessionID is provided, it also attempts to locate deliverables
// via output/<sessionID>/ or job ID / workspace output file paths referenced in the session's history.
func (s *Service) ListJobDeliverables(ctx context.Context, bot BotProfile, rawJobID, sessionID, agentID string) (*JobDeliverablesResponse, error) {
	jobID, err := ValidateSafeSegment(rawJobID)
	if err != nil {
		return nil, fmt.Errorf("%w: 无效的任务 ID", ErrInvalid)
	}
	cleanSessionID := strings.TrimSpace(sessionID)

	botResolved, err := resolveBotFS(ctx, s.options.Resolver, bot.ConnectionID, bot.Workspace)
	if err != nil {
		return nil, fmt.Errorf("resolve bot workspace: %w", err)
	}

	primaryOutputDir := joinTargetPath(bot.ConnectionID, botResolved.Workspace, "output", jobID)
	items, foundDir := s.scanDeliverablesDir(ctx, botResolved.FileSystem, bot, botResolved.Workspace, primaryOutputDir, path.Join("output", jobID), cleanSessionID)
	outputDir := primaryOutputDir

	// Fallback #1: when queried by a session row whose output folder uses session_id directly.
	if !foundDir && cleanSessionID != "" && cleanSessionID != jobID {
		if validSessSeg, segErr := ValidateSafeSegment(cleanSessionID); segErr == nil {
			altDir := joinTargetPath(bot.ConnectionID, botResolved.Workspace, "output", validSessSeg)
			if altItems, ok := s.scanDeliverablesDir(ctx, botResolved.FileSystem, bot, botResolved.Workspace, altDir, path.Join("output", validSessSeg), cleanSessionID); ok {
				items = altItems
				outputDir = altDir
				foundDir = true
			}
		}
	}

	// Fallback #2: inspect session history for an invoked job-YYYYMMDD-... output folder or mentioned output files.
	if !foundDir && cleanSessionID != "" && s.options.HistoryReader != nil {
		resolvedAgentID := s.resolveDeliverablesAgentID(ctx, bot, cleanSessionID, agentID)
		if messages, histErr := s.options.HistoryReader(ctx, resolvedAgentID, cleanSessionID, 80); histErr == nil && len(messages) > 0 {
			if histItems, histDir, ok := s.discoverDeliverablesFromHistory(ctx, botResolved.FileSystem, bot, botResolved.Workspace, cleanSessionID, messages); ok {
				items = histItems
				if histDir != "" {
					outputDir = histDir
				}
			}
		}
	}

	if items == nil {
		items = []DeliverableItem{}
	}
	sortDeliverableItems(items)

	return &JobDeliverablesResponse{
		JobID:     jobID,
		OutputDir: outputDir,
		Items:     items,
	}, nil
}

func (s *Service) scanDeliverablesDir(
	ctx context.Context,
	fs targetfs.FileSystem,
	bot BotProfile,
	workspace string,
	absDir string,
	relPrefix string,
	sessionID string,
) ([]DeliverableItem, bool) {
	listed, err := fs.List(ctx, targetfs.ListRequest{Path: absDir, Depth: 4})
	if err != nil {
		return nil, false
	}
	items := make([]DeliverableItem, 0, len(listed.Items))
	var walk func(prefix string, entries []targetfs.Entry)
	walk = func(prefix string, entries []targetfs.Entry) {
		for _, entry := range entries {
			if len(items) >= maxDeliverablesCount {
				return
			}
			if strings.HasPrefix(entry.Name, ".") {
				continue
			}
			rel := path.Join(prefix, entry.Name)
			if entry.IsDir {
				if entry.Children != nil {
					walk(rel, *entry.Children)
				}
				continue
			}
			absPath := entry.Path
			if strings.TrimSpace(absPath) == "" {
				absPath = joinTargetPath(bot.ConnectionID, workspace, rel)
			}
			items = append(items, DeliverableItem{
				Name:         entry.Name,
				Path:         absPath,
				RelativePath: rel,
				Size:         entry.Size,
				Kind:         ClassifyDeliverableKind(entry.Name),
				Mime:         detectDeliverableMime(entry.Name),
				RawURL:       buildFilesRawURL(absPath, bot.ConnectionID, sessionID),
			})
		}
	}
	walk(relPrefix, listed.Items)
	return items, true
}

func (s *Service) resolveDeliverablesAgentID(ctx context.Context, bot BotProfile, sessionID, explicitAgentID string) string {
	if trimmed := strings.TrimSpace(explicitAgentID); trimmed != "" {
		return trimmed
	}
	if s.options.Store != nil && sessionID != "" {
		if sess, err := s.options.Store.FindSessionByID(ctx, sessionID); err == nil && sess != nil {
			if aid, ok := sess["agent_id"].(string); ok && strings.TrimSpace(aid) != "" {
				return strings.TrimSpace(aid)
			}
		}
	}
	return bot.DefaultAgentID
}

func (s *Service) discoverDeliverablesFromHistory(
	ctx context.Context,
	fs targetfs.FileSystem,
	bot BotProfile,
	workspace string,
	sessionID string,
	messages []map[string]any,
) ([]DeliverableItem, string, bool) {
	// First look for a dispatched job-<stamp>-<hex> ID with a matching output/<jobId>/ directory.
	seenJobs := map[string]struct{}{}
	for _, msg := range messages {
		text, _ := msg["text"].(string)
		if text == "" {
			continue
		}
		for _, m := range jobIDMentionPattern.FindAllStringSubmatch(text, -1) {
			if len(m) < 2 {
				continue
			}
			candJobID := m[1]
			if _, seen := seenJobs[candJobID]; seen {
				continue
			}
			seenJobs[candJobID] = struct{}{}
			if _, validErr := ValidateSafeSegment(candJobID); validErr != nil {
				continue
			}
			candDir := joinTargetPath(bot.ConnectionID, workspace, "output", candJobID)
			if items, ok := s.scanDeliverablesDir(ctx, fs, bot, workspace, candDir, path.Join("output", candJobID), sessionID); ok && len(items) > 0 {
				return items, candDir, true
			}
		}
	}

	// Next look for concrete files under <bot.workspace> mentioned in assistant messages (e.g. output/foo/video.mp4).
	wsNorm := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(workspace), "\\", "/"), "/")
	if wsNorm == "" {
		return nil, "", false
	}
	seenRel := map[string]struct{}{}
	found := make([]DeliverableItem, 0, 8)
	var firstParent string

	for _, msg := range messages {
		role, _ := msg["role"].(string)
		if role != "" && role != "assistant" {
			continue
		}
		text, _ := msg["text"].(string)
		if text == "" {
			continue
		}
		for _, match := range deliverablePathPattern.FindAllStringSubmatch(text, -1) {
			if len(found) >= maxDeliverablesCount {
				break
			}
			if len(match) < 2 {
				continue
			}
			rel, abs, ok := resolveWorkspaceDeliverableCandidate(bot.ConnectionID, workspace, wsNorm, match[1])
			if !ok {
				continue
			}
			// Avoid accidentally treating inbox/ or .agents/ files as job outputs.
			lowRel := strings.ToLower(rel)
			if strings.HasPrefix(lowRel, "inbox/") || strings.HasPrefix(lowRel, ".agents/") || lowRel == "agents.md" {
				continue
			}
			if _, dup := seenRel[lowRel]; dup {
				continue
			}
			info, statErr := fs.Stat(ctx, abs)
			if statErr != nil || info.IsDir {
				continue
			}
			seenRel[lowRel] = struct{}{}
			name := path.Base(rel)
			itemPath := abs
			if strings.TrimSpace(info.Path) != "" {
				itemPath = info.Path
			}
			if firstParent == "" {
				firstParent = parentDirOf(bot.ConnectionID, itemPath)
			}
			found = append(found, DeliverableItem{
				Name:         name,
				Path:         itemPath,
				RelativePath: rel,
				Size:         info.Size,
				Kind:         ClassifyDeliverableKind(name),
				Mime:         detectDeliverableMime(name),
				RawURL:       buildFilesRawURL(itemPath, bot.ConnectionID, sessionID),
			})
		}
	}
	if len(found) == 0 {
		return nil, "", false
	}
	return found, firstParent, true
}

func resolveWorkspaceDeliverableCandidate(connectionID, workspace, wsNorm, raw string) (rel string, abs string, ok bool) {
	cand := strings.TrimSpace(raw)
	if cand == "" || strings.ContainsAny(cand, "\x00\r\n") {
		return "", "", false
	}
	norm := strings.ReplaceAll(cand, "\\", "/")
	if strings.Contains(norm, "..") {
		return "", "", false
	}
	// Strip line/column anchors if any (e.g. file.md:10).
	if !strings.HasPrefix(norm, "http://") && !strings.HasPrefix(norm, "https://") {
		if idx := strings.LastIndex(norm, ":"); idx > 1 {
			if _, err := strconv.Atoi(norm[idx+1:]); err == nil {
				norm = norm[:idx]
			}
		}
	} else {
		return "", "", false
	}

	wsPrefix := wsNorm + "/"
	if isAbsolutePath(cand) {
		if strings.HasPrefix(strings.ToLower(norm), strings.ToLower(wsPrefix)) {
			rel = strings.TrimLeft(path.Clean("/"+norm[len(wsPrefix):]), "/")
		} else {
			return "", "", false
		}
	} else {
		cleaned := strings.TrimLeft(path.Clean("/"+norm), "/")
		// Only auto-probe relative paths that look like output folders or have an explicit file extension.
		if cleaned == "" || strings.HasPrefix(cleaned, ".") || path.Ext(cleaned) == "" {
			return "", "", false
		}
		if !strings.HasPrefix(strings.ToLower(cleaned), "output/") &&
			!strings.HasPrefix(strings.ToLower(cleaned), "deliverables/") &&
			!strings.HasPrefix(strings.ToLower(cleaned), "exports/") &&
			!strings.HasPrefix(strings.ToLower(cleaned), "dist/") {
			return "", "", false
		}
		rel = cleaned
	}
	if rel == "" || strings.Contains(rel, "..") {
		return "", "", false
	}
	segments := strings.Split(rel, "/")
	for _, seg := range segments {
		if seg == "" || strings.HasPrefix(seg, ".") {
			return "", "", false
		}
	}
	if path.Ext(segments[len(segments)-1]) == "" {
		return "", "", false
	}
	abs = joinTargetPath(connectionID, workspace, segments...)
	return rel, abs, true
}

func sortDeliverableItems(items []DeliverableItem) {
	sort.SliceStable(items, func(i, j int) bool {
		ri, rj := deliverableKindRank(items[i].Kind), deliverableKindRank(items[j].Kind)
		if ri != rj {
			return ri < rj
		}
		return strings.ToLower(items[i].RelativePath) < strings.ToLower(items[j].RelativePath)
	})
}

func (s *Service) handleInboxUpload(w http.ResponseWriter, r *http.Request, id string) {
	bot, err := s.registry.Find(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}

	// Allow small overhead above 200 MiB for multipart headers & boundaries.
	r.Body = http.MaxBytesReader(w, r.Body, maxInboxDropUploadBytes+(2<<20))
	if err := r.ParseMultipartForm(inboxDropMemoryLimit); err != nil {
		writeJSONError(w, http.StatusBadRequest, "解析投递素材失败（单次上限 200MB）: "+err.Error())
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	rawBatchID := ""
	if r.MultipartForm != nil {
		if vals := r.MultipartForm.Value["batch_id"]; len(vals) > 0 {
			rawBatchID = vals[0]
		}
	}

	var fileHeaders []*multipart.FileHeader
	if r.MultipartForm != nil {
		for _, field := range []string{"file", "files"} {
			fileHeaders = append(fileHeaders, r.MultipartForm.File[field]...)
		}
	}
	if len(fileHeaders) == 0 {
		writeJSONError(w, http.StatusBadRequest, "请提供至少一个素材文件（表单字段 file 或 files）")
		return
	}

	opened := make([]multipart.File, 0, len(fileHeaders))
	defer func() {
		for _, f := range opened {
			_ = f.Close()
		}
	}()

	inputs := make([]InboxDropInput, 0, len(fileHeaders))
	for _, fh := range fileHeaders {
		f, openErr := fh.Open()
		if openErr != nil {
			writeJSONError(w, http.StatusBadRequest, "读取上传文件失败: "+openErr.Error())
			return
		}
		opened = append(opened, f)
		inputs = append(inputs, InboxDropInput{
			Name:   rawMultipartFilename(fh),
			Reader: f,
			Size:   fh.Size,
		})
	}

	resp, err := s.StageInboxDrop(r.Context(), *bot, rawBatchID, inputs)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Service) handleListInbox(w http.ResponseWriter, r *http.Request, id string) {
	bot, err := s.registry.Find(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	limit := defaultInboxListBatches
	if rawLimit := strings.TrimSpace(r.URL.Query().Get("limit")); rawLimit != "" {
		if parsed, parseErr := strconv.Atoi(rawLimit); parseErr == nil && parsed > 0 {
			limit = parsed
		}
	}
	resp, err := s.ListInboxMaterials(r.Context(), *bot, limit)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Service) handleJobDeliverables(w http.ResponseWriter, r *http.Request, id, jobID string) {
	bot, err := s.registry.Find(r.Context(), id)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	sessionID := strings.TrimSpace(r.URL.Query().Get("session_id"))
	agentID := strings.TrimSpace(r.URL.Query().Get("agent_id"))
	resp, err := s.ListJobDeliverables(r.Context(), *bot, jobID, sessionID, agentID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}
