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

// exportRemoteScrapeResult writes one dedicated UTF-8 BOM CSV file for a single remote_scrape run
// (i.e. one parameter set -> one file, such as one SPU per CSV), and trims oversized inline previews
// so Agents receive complete data on disk without overflowing context limits.
func (s *Service) exportRemoteScrapeResult(
	ctx context.Context,
	payload map[string]any,
	data map[string]any,
) {
	if len(data) == 0 {
		return
	}
	columns, rows := extractScrapeColumnsAndRows(data)
	if len(rows) == 0 || len(columns) == 0 {
		return
	}

	params := extractStringMapFromAny(payload["params"])
	for k, v := range extractStringMapFromAny(data["params"]) {
		if v != "" {
			params[k] = v
		}
	}

	now := time.Now()
	taskName := strings.TrimSpace(stringField(data, "task_name"))
	autoName := buildPerParamCSVFileName(now, taskName, params)

	baseDir := s.defaultScrapeExportBaseDir(ctx)
	outputPath := strings.TrimSpace(stringField(payload, "output_path"))
	outputDir := strings.TrimSpace(stringField(payload, "output_dir"))

	var targetPath string
	if outputPath != "" {
		cleanOut := filepath.Clean(outputPath)
		if !filepath.IsAbs(cleanOut) {
			if outputDir != "" {
				dir := filepath.Clean(outputDir)
				if !filepath.IsAbs(dir) {
					dir = filepath.Join(baseDir, dir)
				}
				cleanOut = filepath.Join(dir, cleanOut)
			} else {
				cleanOut = filepath.Join(baseDir, cleanOut)
			}
		}
		if strings.EqualFold(filepath.Ext(cleanOut), "") {
			cleanOut += ".csv"
		}
		targetPath = cleanOut
	} else {
		dir := ""
		if outputDir != "" {
			cleanDir := filepath.Clean(outputDir)
			if filepath.IsAbs(cleanDir) {
				dir = cleanDir
			} else {
				dir = filepath.Join(baseDir, cleanDir)
			}
		} else {
			dir = filepath.Join(baseDir, "exports", now.Format("2006-01-02"))
		}
		targetPath = filepath.Join(dir, autoName)
	}

	if absPath, err := filepath.Abs(targetPath); err == nil {
		targetPath = absPath
	}

	csvBytes, err := formatScrapeRowsCSVWithBOM(columns, rows)
	if err != nil {
		s.logger.Warn("format remote scrape csv failed", "error", err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		s.logger.Warn("create remote scrape export dir failed", "dir", filepath.Dir(targetPath), "error", err)
		return
	}
	if err := os.WriteFile(targetPath, csvBytes, 0o644); err != nil {
		s.logger.Warn("write remote scrape csv failed", "path", targetPath, "error", err)
		return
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
	}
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
