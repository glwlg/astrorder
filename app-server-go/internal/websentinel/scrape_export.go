package websentinel

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const remoteScrapeInlinePreviewCap = 50

var unsafeFilenameRe = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]+`)
var multiUnderscoreRe = regexp.MustCompile(`_+`)

// SavedScrapeTaskSummary describes a parameterized scrape task saved in the extension / synced config.
type SavedScrapeTaskSummary struct {
	ID             string                       `json:"id"`
	Name           string                       `json:"name"`
	TargetURL      string                       `json:"target_url,omitempty"`
	URLPattern     string                       `json:"url_pattern,omitempty"`
	Mode           string                       `json:"mode,omitempty"`
	PaginationMode string                       `json:"pagination_mode,omitempty"`
	HasDetailTable bool                         `json:"has_detail_table,omitempty"`
	InputParams    []SavedScrapeTaskParamSummary `json:"input_params,omitempty"`
	UpdatedAt      string                       `json:"updated_at,omitempty"`
}

// SavedScrapeTaskParamSummary describes one runtime input parameter of a saved scrape task.
type SavedScrapeTaskParamSummary struct {
	Key          string   `json:"key"`
	Label        string   `json:"label,omitempty"`
	DefaultValue string   `json:"default_value,omitempty"`
	Options      []string `json:"options,omitempty"`
}

func sanitizeExportFileSegment(raw string, maxRunes int) string {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return ""
	}
	clean = unsafeFilenameRe.ReplaceAllString(clean, "_")
	clean = strings.Join(strings.Fields(clean), "_")
	clean = multiUnderscoreRe.ReplaceAllString(clean, "_")
	clean = strings.Trim(clean, "._-")
	if maxRunes > 0 {
		runes := []rune(clean)
		if len(runes) > maxRunes {
			clean = strings.Trim(string(runes[:maxRunes]), "._-")
		}
	}
	return clean
}

func paramFilenameSortWeight(key string) int {
	k := strings.ToLower(strings.TrimSpace(key))
	switch {
	case strings.Contains(k, "shop") || strings.Contains(k, "store") || strings.Contains(k, "店"):
		return 10
	case strings.Contains(k, "region") || strings.Contains(k, "site") || strings.Contains(k, "区") || strings.Contains(k, "站"):
		return 20
	case strings.Contains(k, "spu") || strings.Contains(k, "sku") || strings.Contains(k, "product") || strings.Contains(k, "item") || strings.Contains(k, "id"):
		return 30
	default:
		return 50
	}
}

func buildPerParamCSVFileName(now time.Time, taskName string, params map[string]string) string {
	dateStr := now.Format("2006-01-02")
	parts := []string{dateStr}
	if taskSlug := sanitizeExportFileSegment(taskName, 26); taskSlug != "" {
		parts = append(parts, taskSlug)
	} else {
		parts = append(parts, "scrape")
	}

	keys := make([]string, 0, len(params))
	for k, v := range params {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		wi, wj := paramFilenameSortWeight(keys[i]), paramFilenameSortWeight(keys[j])
		if wi != wj {
			return wi < wj
		}
		return keys[i] < keys[j]
	})
	paramAdded := 0
	for _, k := range keys {
		if seg := sanitizeExportFileSegment(params[k], 28); seg != "" {
			parts = append(parts, seg)
			paramAdded++
			if paramAdded >= 4 {
				break
			}
		}
	}
	if paramAdded == 0 {
		parts = append(parts, now.Format("150405"))
	}
	return strings.Join(parts, "_") + ".csv"
}

func (s *Service) defaultScrapeExportBaseDir(ctx context.Context) string {
	if s.options.BotController != nil {
		if info, err := s.options.BotController.GetPluginBot(ctx, PluginID); err == nil && info != nil {
			if ws := strings.TrimSpace(info.Workspace); ws != "" {
				return ws
			}
		}
	}
	if ws := strings.TrimSpace(s.options.DefaultWorkspace); ws != "" {
		return ws
	}
	return filepath.Join(os.TempDir(), "astrorder-web-sentinel")
}

func extractStringMapFromAny(raw any) map[string]string {
	out := map[string]string{}
	m, ok := raw.(map[string]any)
	if !ok || len(m) == 0 {
		return out
	}
	for k, v := range m {
		ck := strings.TrimSpace(k)
		if ck == "" || v == nil {
			continue
		}
		out[ck] = strings.TrimSpace(fmt.Sprint(v))
	}
	return out
}

func extractScrapeColumnsAndRows(data map[string]any) ([]string, []map[string]string) {
	if len(data) == 0 {
		return nil, nil
	}
	cols := []string{}
	seenCol := map[string]struct{}{}
	addCol := func(c string) {
		cc := strings.TrimSpace(c)
		if cc == "" {
			return
		}
		if _, ok := seenCol[cc]; !ok {
			seenCol[cc] = struct{}{}
			cols = append(cols, cc)
		}
	}

	if rawCols, ok := data["columns"].([]any); ok {
		for _, item := range rawCols {
			if item != nil {
				addCol(fmt.Sprint(item))
			}
		}
	} else if strCols, ok := data["columns"].([]string); ok {
		for _, c := range strCols {
			addCol(c)
		}
	}

	var rows []map[string]string
	switch rawRows := data["rows"].(type) {
	case []any:
		rows = make([]map[string]string, 0, len(rawRows))
		for _, item := range rawRows {
			rec, ok := item.(map[string]any)
			if !ok {
				continue
			}
			row := make(map[string]string, len(rec))
			for k, v := range rec {
				addCol(k)
				if v == nil {
					row[k] = ""
				} else {
					row[k] = fmt.Sprint(v)
				}
			}
			rows = append(rows, row)
		}
	case []map[string]string:
		rows = make([]map[string]string, 0, len(rawRows))
		for _, rec := range rawRows {
			cp := make(map[string]string, len(rec))
			for k, v := range rec {
				addCol(k)
				cp[k] = v
			}
			rows = append(rows, cp)
		}
	}

	return cols, rows
}

func formatScrapeRowsCSVWithBOM(columns []string, rows []map[string]string) ([]byte, error) {
	var buf bytes.Buffer
	// UTF-8 BOM so Excel on Windows opens Chinese headers & cells without mojibake
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	w := csv.NewWriter(&buf)
	w.UseCRLF = true
	if err := w.Write(columns); err != nil {
		return nil, err
	}
	record := make([]string, len(columns))
	for _, row := range rows {
		for i, col := range columns {
			record[i] = row[col]
		}
		if err := w.Write(record); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func isPathWithinRoot(root, candidate string, allowEqual bool) bool {
	absRoot, err1 := filepath.Abs(root)
	absCand, err2 := filepath.Abs(candidate)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(absRoot, absCand)
	if err != nil {
		return false
	}
	if rel == "." {
		return allowEqual
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false
	}
	return true
}

// evalSymlinksWithMissingTail resolves symlinks for the deepest existing ancestor of p
// and re-attaches the non-existent tail so containment checks catch symlink escapes even
// before target directories or files are created.
func evalSymlinksWithMissingTail(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	curr := filepath.Clean(abs)
	var tail []string
	for {
		resolved, evalErr := filepath.EvalSymlinks(curr)
		if evalErr == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return filepath.Clean(resolved), nil
		}
		if !os.IsNotExist(evalErr) {
			return "", evalErr
		}
		parent := filepath.Dir(curr)
		if parent == curr {
			return abs, nil
		}
		tail = append(tail, filepath.Base(curr))
		curr = parent
	}
}

func validateExportPathFragment(raw string) error {
	if strings.ContainsRune(raw, 0) {
		return fmt.Errorf("%w: export path contains null byte", ErrInvalid)
	}
	// Reject Windows-style traversal segments even when running on POSIX hosts.
	norm := strings.ReplaceAll(raw, "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return fmt.Errorf("%w: export path must not contain '..' traversal segments", ErrInvalid)
		}
	}
	return nil
}

// resolveControlledExportPath confines output_dir and output_path strictly inside baseDir,
// blocking directory traversal, absolute paths outside baseDir, symlink escapes, and non-CSV targets.
func resolveControlledExportPath(baseDir, outputDir, outputPath, autoName string, now time.Time) (string, error) {
	cleanBase := strings.TrimSpace(baseDir)
	if cleanBase == "" {
		cleanBase = filepath.Join(os.TempDir(), "astrorder-web-sentinel")
	}
	absBase, err := filepath.Abs(cleanBase)
	if err != nil {
		return "", fmt.Errorf("%w: resolve export base directory: %v", ErrInvalid, err)
	}
	realBase, err := evalSymlinksWithMissingTail(absBase)
	if err != nil {
		return "", fmt.Errorf("%w: resolve export base symlinks: %v", ErrInvalid, err)
	}

	rawOutDir := strings.TrimSpace(outputDir)
	rawOutPath := strings.TrimSpace(outputPath)
	if rawOutDir != "" {
		if err := validateExportPathFragment(rawOutDir); err != nil {
			return "", err
		}
	}
	if rawOutPath != "" {
		if err := validateExportPathFragment(rawOutPath); err != nil {
			return "", err
		}
	}

	resolveSubDir := func(rawDir string) (string, error) {
		cleanDir := filepath.Clean(rawDir)
		var candidate string
		if filepath.IsAbs(cleanDir) {
			candidate = cleanDir
		} else {
			candidate = filepath.Join(absBase, cleanDir)
		}
		if !isPathWithinRoot(absBase, candidate, true) {
			return "", fmt.Errorf("%w: output_dir %q escapes controlled export directory", ErrInvalid, rawDir)
		}
		realCand, evalErr := evalSymlinksWithMissingTail(candidate)
		if evalErr != nil {
			return "", fmt.Errorf("%w: invalid output_dir %q: %v", ErrInvalid, rawDir, evalErr)
		}
		if !isPathWithinRoot(realBase, realCand, true) {
			return "", fmt.Errorf("%w: output_dir %q resolves outside controlled export directory", ErrInvalid, rawDir)
		}
		return realCand, nil
	}

	var candidateTarget string
	if rawOutPath != "" {
		cleanOut := filepath.Clean(rawOutPath)
		if filepath.IsAbs(cleanOut) {
			candidateTarget = cleanOut
		} else if rawOutDir != "" {
			dir, dirErr := resolveSubDir(rawOutDir)
			if dirErr != nil {
				return "", dirErr
			}
			candidateTarget = filepath.Join(dir, cleanOut)
		} else {
			candidateTarget = filepath.Join(absBase, cleanOut)
		}
		baseName := filepath.Base(candidateTarget)
		if baseName == "" || baseName == "." || baseName == ".." || strings.HasPrefix(baseName, ".") {
			return "", fmt.Errorf("%w: invalid export filename %q", ErrInvalid, baseName)
		}
		ext := filepath.Ext(baseName)
		if ext == "" {
			candidateTarget += ".csv"
		} else if !strings.EqualFold(ext, ".csv") {
			return "", fmt.Errorf("%w: export output_path must use .csv extension (got %q)", ErrInvalid, ext)
		}
	} else {
		var dir string
		if rawOutDir != "" {
			resolvedDir, dirErr := resolveSubDir(rawOutDir)
			if dirErr != nil {
				return "", dirErr
			}
			dir = resolvedDir
		} else {
			dir = filepath.Join(realBase, "exports", now.Format("2006-01-02"))
		}
		candidateTarget = filepath.Join(dir, autoName)
	}

	absTarget, err := filepath.Abs(candidateTarget)
	if err != nil {
		return "", fmt.Errorf("%w: resolve export path: %v", ErrInvalid, err)
	}
	if !isPathWithinRoot(absBase, absTarget, false) && !isPathWithinRoot(realBase, absTarget, false) {
		return "", fmt.Errorf("%w: output_path %q escapes controlled export directory", ErrInvalid, rawOutPath)
	}

	// Reject existing symlinks or directories directly at the target path.
	if linfo, lerr := os.Lstat(absTarget); lerr == nil {
		if linfo.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%w: export target must not be a symlink", ErrInvalid)
		}
		if linfo.IsDir() {
			return "", fmt.Errorf("%w: export target is a directory", ErrInvalid)
		}
	}

	realTarget, err := evalSymlinksWithMissingTail(absTarget)
	if err != nil {
		return "", fmt.Errorf("%w: resolve export target symlinks: %v", ErrInvalid, err)
	}
	if !isPathWithinRoot(realBase, realTarget, false) {
		return "", fmt.Errorf("%w: output_path %q resolves outside controlled export directory", ErrInvalid, rawOutPath)
	}
	return realTarget, nil
}

// exportRemoteScrapeResult redacts scraped rows with Astrorder's global privacy engine,
// writes one dedicated UTF-8 BOM CSV file inside the controlled export directory,
// and trims oversized inline previews so Agents receive complete data on disk safely.
func (s *Service) exportRemoteScrapeResult(
	ctx context.Context,
	payload map[string]any,
	data map[string]any,
) error {
	if len(data) == 0 {
		return nil
	}
	columns, rows := extractScrapeColumnsAndRows(data)
	if len(rows) == 0 || len(columns) == 0 {
		return nil
	}

	params := extractStringMapFromAny(payload["params"])
	for k, v := range extractStringMapFromAny(data["params"]) {
		if v != "" {
			params[k] = v
		}
	}

	now := time.Now()
	pageURL := nonEmpty(stringField(data, "page_url"), stringField(payload, "target_url"))
	taskName := strings.TrimSpace(stringField(data, "task_name"))

	// Apply global privacy redaction BEFORE writing CSV to disk and BEFORE returning inline rows to Agent.
	red := s.newRedactor(ctx, "websentinel:scrape", pageURL, taskName, "websentinel.scrape", "file")
	taskName = red.Text(taskName)
	if taskName != "" {
		data["task_name"] = taskName
	}
	if len(params) > 0 {
		params = red.StringMap(params)
	}
	redactedRows := make([]map[string]string, len(rows))
	for i, row := range rows {
		redactedRows[i] = red.StringMap(row)
	}
	rows = redactedRows
	red.RecordAudit(ctx, PluginID, "网页采集落盘数据")

	autoName := buildPerParamCSVFileName(now, taskName, params)
	baseDir := s.defaultScrapeExportBaseDir(ctx)
	outputPath := strings.TrimSpace(stringField(payload, "output_path"))
	outputDir := strings.TrimSpace(stringField(payload, "output_dir"))

	targetPath, err := resolveControlledExportPath(baseDir, outputDir, outputPath, autoName, now)
	if err != nil {
		return err
	}

	csvBytes, err := formatScrapeRowsCSVWithBOM(columns, rows)
	if err != nil {
		s.logger.Warn("format remote scrape csv failed", "error", err)
		return err
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		s.logger.Warn("create remote scrape export dir failed", "dir", filepath.Dir(targetPath), "error", err)
		return err
	}
	if err := os.WriteFile(targetPath, csvBytes, 0o644); err != nil {
		s.logger.Warn("write remote scrape csv failed", "path", targetPath, "error", err)
		return err
	}

	data["csv_path"] = targetPath
	data["file_name"] = filepath.Base(targetPath)
	data["row_count"] = len(rows)
	if len(params) > 0 {
		data["params"] = params
	}

	if len(rows) > remoteScrapeInlinePreviewCap && !boolField(payload, "return_all_rows") {
		preview := make([]map[string]string, remoteScrapeInlinePreviewCap)
		copy(preview, rows[:remoteScrapeInlinePreviewCap])
		data["rows"] = preview
		data["rows_preview_only"] = true
		data["export_note"] = fmt.Sprintf(
			"完整 %d 条数据已按本次入参单独导出至 %s（此处仅内联展示前 %d 条预览，请直接读取该 CSV 文件进行分析）。",
			len(rows),
			targetPath,
			remoteScrapeInlinePreviewCap,
		)
	} else {
		data["rows"] = rows
	}
	return nil
}

func decodeSyncedScrapeTaskSummaries(raw json.RawMessage) []SavedScrapeTaskSummary {
	if len(bytes.TrimSpace(raw)) == 0 {
		return []SavedScrapeTaskSummary{}
	}
	var parsed []struct {
		ID             string `json:"id"`
		Name           string `json:"name"`
		TargetURL      string `json:"targetUrl"`
		URLPattern     string `json:"urlPattern"`
		Mode           string `json:"mode"`
		PaginationMode string `json:"paginationMode"`
		UpdatedAt      string `json:"updatedAt"`
		InputParams    []struct {
			Key          string   `json:"key"`
			Label        string   `json:"label"`
			DefaultValue string   `json:"defaultValue"`
			Options      []string `json:"options"`
		} `json:"inputParams"`
		DetailEnrich *struct {
			Enabled     bool `json:"enabled"`
			DetailTable *struct {
				Enabled bool `json:"enabled"`
			} `json:"detailTable"`
		} `json:"detailEnrich"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return []SavedScrapeTaskSummary{}
	}
	out := make([]SavedScrapeTaskSummary, 0, len(parsed))
	for _, t := range parsed {
		targetURL := strings.TrimSpace(t.TargetURL)
		if targetURL == "" {
			pat := strings.TrimSpace(t.URLPattern)
			if (strings.HasPrefix(pat, "http://") || strings.HasPrefix(pat, "https://")) && !strings.Contains(pat, "*") {
				targetURL = pat
			}
		}
		params := make([]SavedScrapeTaskParamSummary, 0, len(t.InputParams))
		for _, p := range t.InputParams {
			k := strings.TrimSpace(p.Key)
			if k == "" {
				continue
			}
			params = append(params, SavedScrapeTaskParamSummary{
				Key:          k,
				Label:        strings.TrimSpace(p.Label),
				DefaultValue: p.DefaultValue,
				Options:      p.Options,
			})
		}
		hasDetailTable := t.DetailEnrich != nil && t.DetailEnrich.Enabled &&
			t.DetailEnrich.DetailTable != nil && t.DetailEnrich.DetailTable.Enabled
		out = append(out, SavedScrapeTaskSummary{
			ID:             strings.TrimSpace(t.ID),
			Name:           strings.TrimSpace(t.Name),
			TargetURL:      targetURL,
			URLPattern:     strings.TrimSpace(t.URLPattern),
			Mode:           strings.TrimSpace(t.Mode),
			PaginationMode: strings.TrimSpace(t.PaginationMode),
			HasDetailTable: hasDetailTable,
			InputParams:    params,
			UpdatedAt:      strings.TrimSpace(t.UpdatedAt),
		})
	}
	return out
}

// ListSavedScrapeTasks lists saved parameterized scrape tasks from the live connected extension
// (falling back to the last synced config when offline).
func (s *Service) ListSavedScrapeTasks(ctx context.Context) (map[string]any, error) {
	if !s.isEnabled() {
		return nil, ErrDisabled
	}
	online, lastSeen, _ := s.ExtensionStatus()
	if online {
		if res, err := s.DispatchRemoteCommand(ctx, "list_scrape_tasks", nil, 10*time.Second); err == nil && res.OK {
			tasks := res.Data["tasks"]
			if tasks == nil {
				tasks = []SavedScrapeTaskSummary{}
			}
			return map[string]any{
				"online":    true,
				"last_seen": lastSeen,
				"source":    "extension_live",
				"tasks":     tasks,
			}, nil
		}
	}
	cfg := s.GetSyncedConfig(ctx)
	tasks := []SavedScrapeTaskSummary{}
	if cfg != nil {
		tasks = decodeSyncedScrapeTaskSummaries(cfg.ScrapeTasks)
	}
	return map[string]any{
		"online":    online,
		"last_seen": lastSeen,
		"source":    "synced_config",
		"tasks":     tasks,
	}, nil
}
