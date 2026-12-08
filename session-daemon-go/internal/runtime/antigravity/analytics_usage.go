package antigravity

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
)

const usageCacheVersion = 2

type convSlotBucket struct {
	Slot15m    int64  `json:"s"`
	Model      string `json:"m"`
	Calls      int64  `json:"c"`
	Input      int64  `json:"in"`
	Output     int64  `json:"out"`
	CacheRead  int64  `json:"cr"`
	CacheWrite int64  `json:"cw"`
	Reasoning  int64  `json:"r"`
}

type cachedConvEntry struct {
	ModUnixNano int64  `json:"mt"`
	Size        int64  `json:"sz"`
	WalModNS    int64  `json:"wmt,omitempty"`
	WalSize     int64  `json:"wsz,omitempty"`
	UpdatedUnix int64  `json:"ut"`
	Model       string `json:"model"`

	// Incremental SQLite + transcript.jsonl watermarks (v2).
	// Buckets holds the sealed immutable rollup for steps with idx < NextStepIdx.
	// TailBuckets holds the live unsealed tail for steps with idx >= NextStepIdx.
	NextStepIdx      int64            `json:"nsi,omitempty"`
	NextGenIdx       int64            `json:"ngi,omitempty"`
	CurrentGenModel  string           `json:"cgm,omitempty"`
	LastPlannerModel string           `json:"lpm,omitempty"`
	TranscriptOffset int64            `json:"toff,omitempty"`
	TranscriptSize   int64            `json:"tsz,omitempty"`
	TranscriptModNS  int64            `json:"tmt,omitempty"`
	Buckets          []convSlotBucket `json:"b,omitempty"`
	TailBuckets      []convSlotBucket `json:"tb,omitempty"`
}

type diskUsageCache struct {
	Version int                        `json:"version"`
	Entries map[string]cachedConvEntry `json:"entries"`
}

type summaryCatalogMeta struct {
	title     string
	workspace string
}

func loadConversationSummariesMap(ctx context.Context, home string, posixPaths bool) map[string]summaryCatalogMeta {
	out := map[string]summaryCatalogMeta{}
	dbPaths := []string{
		filepath.Join(home, ".gemini", "antigravity", "conversation_summaries.db"),
		filepath.Join(home, ".gemini", "antigravity-cli", "conversation_summaries.db"),
	}
	for _, dbPath := range dbPaths {
		db, err := openNative(dbPath)
		if err != nil {
			continue
		}
		rows, err := db.QueryContext(ctx, `SELECT conversation_id, title, workspace_uris FROM conversation_summaries WHERE killed=0`)
		if err != nil {
			db.Close()
			continue
		}
		for rows.Next() {
			var id, title, uris string
			if err := rows.Scan(&id, &title, &uris); err != nil || !validID(id) {
				continue
			}
			workspace := ""
			var paths []string
			if json.Unmarshal([]byte(uris), &paths) == nil && len(paths) > 0 {
				if u, e := url.Parse(paths[0]); e == nil && u.Scheme == "file" {
					workspace = u.Path
					if posixPaths {
						if workspace != "" {
							workspace = path.Clean(workspace)
						}
					} else {
						if runtime.GOOS == "windows" {
							workspace = strings.TrimPrefix(workspace, "/")
						}
						workspace = filepath.FromSlash(workspace)
					}
				}
			}
			out[id] = summaryCatalogMeta{
				title:     strings.TrimSpace(title),
				workspace: workspace,
			}
		}
		rows.Close()
		db.Close()
	}
	return out
}

// isTerminalStepStatus reports whether an Antigravity SQLite step status is final.
// Known statuses: 3=DONE, 5=CLEARED/COMPACTED, 6=CANCELED, 7=ERROR, 12=REJECTED.
// Non-terminal/in-flight statuses are 0=UNSPECIFIED, 1=PENDING, 2=RUNNING.
func isTerminalStepStatus(status int) bool {
	switch status {
	case 3, 5, 6, 7, 12:
		return true
	default:
		return false
	}
}

func transcriptLogPath(conversationsDir, id string) string {
	return filepath.Join(filepath.Dir(conversationsDir), "brain", id, ".system_generated", "logs", "transcript.jsonl")
}

func statOptionalFile(p string) (size int64, modNS int64) {
	st, err := os.Stat(p)
	if err != nil || !st.Mode().IsRegular() {
		return 0, 0
	}
	return st.Size(), st.ModTime().UnixNano()
}

var (
	stepIndexKeyBytes = []byte(`"step_index":`)
	plannerTypeBytes  = []byte(`"PLANNER_RESPONSE"`)
	modelKeyBytes     = []byte(`"model"`)
	typePlannerExact  = []byte(`"type":"PLANNER_RESPONSE"`)
	modelExactPrefix  = []byte(`"model":"`)
	contentKeyBytes   = []byte(`"content"`)
	thinkingKeyBytes  = []byte(`"thinking"`)
	toolCallsKeyBytes = []byte(`"tool_calls"`)
)

// transcriptHeaderSlice limits prefix scanning to the JSON metadata header
// before large text fields ("content", "thinking", "tool_calls") so tool output
// containing literal strings like "PLANNER_RESPONSE" never causes false matches.
func transcriptHeaderSlice(line []byte) []byte {
	end := len(line)
	if end > 512 {
		end = 512
	}
	head := line[:end]
	for _, stop := range [][]byte{contentKeyBytes, thinkingKeyBytes, toolCallsKeyBytes} {
		if pos := bytes.Index(head, stop); pos >= 0 && pos < end {
			end = pos
			head = line[:end]
		}
	}
	return head
}

func fastExtractIntField(buf, key []byte) (int64, bool) {
	pos := bytes.Index(buf, key)
	if pos < 0 {
		return 0, false
	}
	i := pos + len(key)
	for i < len(buf) && (buf[i] == ' ' || buf[i] == '\t') {
		i++
	}
	if i >= len(buf) || buf[i] < '0' || buf[i] > '9' {
		return 0, false
	}
	start := i
	for i < len(buf) && buf[i] >= '0' && buf[i] <= '9' {
		i++
	}
	val, err := strconv.ParseInt(string(buf[start:i]), 10, 64)
	if err != nil {
		return 0, false
	}
	return val, true
}

func fastExtractSimpleString(buf, keyPrefix []byte) (string, bool) {
	pos := bytes.Index(buf, keyPrefix)
	if pos < 0 {
		return "", false
	}
	start := pos + len(keyPrefix)
	for i := start; i < len(buf); i++ {
		if buf[i] == '\\' {
			return "", false
		}
		if buf[i] == '"' {
			return strings.TrimSpace(string(buf[start:i])), true
		}
	}
	return "", false
}

func parseTranscriptLineMeta(line []byte) (stepIdx int64, hasStepIdx bool, model string, isPlanner bool) {
	head := transcriptHeaderSlice(line)
	stepIdx, hasStepIdx = fastExtractIntField(head, stepIndexKeyBytes)
	if bytes.Contains(head, typePlannerExact) {
		if m, ok := fastExtractSimpleString(head, modelExactPrefix); ok {
			if hasStepIdx {
				return stepIdx, true, m, true
			}
		}
	}

	// Fallback for non-compact JSON or alternative key ordering (e.g. test fixtures).
	if bytes.Contains(line, plannerTypeBytes) && bytes.Contains(line, modelKeyBytes) {
		var entry struct {
			StepIndex *int64 `json:"step_index"`
			Type      string `json:"type"`
			Model     string `json:"model"`
		}
		if json.Unmarshal(line, &entry) == nil && entry.StepIndex != nil && *entry.StepIndex >= 0 {
			stepIdx = *entry.StepIndex
			hasStepIdx = true
			if entry.Type == "PLANNER_RESPONSE" {
				return stepIdx, true, strings.TrimSpace(entry.Model), true
			}
			return stepIdx, true, "", false
		}
	}
	return stepIdx, hasStepIdx, "", false
}

type transcriptScanResult struct {
	modelsByStep map[int]string
	sealedOffset int64
	sealedModel  string
	fileSize     int64
	fileModNS    int64
}

// scanTranscriptStepModelsIncremental streams brain/<id>/.system_generated/logs/transcript.jsonl
// starting from startOffset in O(1) memory with no file size cap. It advances sealedOffset
// only across complete newline-terminated lines whose step_index < sealedBeforeStepIdx, so
// huge conversations (>24MB, >100MB, ...) only ever read newly appended bytes on later updates.
func scanTranscriptStepModelsIncremental(
	conversationsDir, id string,
	startOffset int64,
	sealedBeforeStepIdx int64,
	prevPlannerModel string,
) transcriptScanResult {
	tPath := transcriptLogPath(conversationsDir, id)
	st, err := os.Stat(tPath)
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 {
		return transcriptScanResult{sealedModel: prevPlannerModel}
	}
	tSize := st.Size()
	tModNS := st.ModTime().UnixNano()

	if startOffset < 0 || startOffset > tSize {
		startOffset = 0
		prevPlannerModel = ""
	}
	if startOffset == tSize {
		return transcriptScanResult{
			sealedOffset: startOffset,
			sealedModel:  prevPlannerModel,
			fileSize:     tSize,
			fileModNS:    tModNS,
		}
	}

	f, err := os.Open(tPath)
	if err != nil {
		return transcriptScanResult{
			sealedOffset: startOffset,
			sealedModel:  prevPlannerModel,
			fileSize:     tSize,
			fileModNS:    tModNS,
		}
	}
	defer f.Close()

	if startOffset > 0 {
		if _, err := f.Seek(startOffset, io.SeekStart); err != nil {
			return transcriptScanResult{
				sealedOffset: startOffset,
				sealedModel:  prevPlannerModel,
				fileSize:     tSize,
				fileModNS:    tModNS,
			}
		}
	}

	modelsByStep := map[int]string{}
	curOffset := startOffset
	sealedOffset := startOffset
	sealedModel := prevPlannerModel
	sawUnsealed := false

	reader := bufio.NewReaderSize(f, 64*1024)
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			// Do not advance past an incomplete line currently being flushed at EOF.
			if line[len(line)-1] != '\n' {
				break
			}
			curOffset += int64(len(line))
			stepIdx, hasStepIdx, m, isPlanner := parseTranscriptLineMeta(line)
			if isPlanner && hasStepIdx && m != "" {
				modelsByStep[int(stepIdx)] = m
			}
			if hasStepIdx {
				if stepIdx < sealedBeforeStepIdx && !sawUnsealed {
					sealedOffset = curOffset
					if isPlanner && m != "" {
						sealedModel = m
					}
				} else if stepIdx >= sealedBeforeStepIdx {
					sawUnsealed = true
				}
			} else if !sawUnsealed {
				sealedOffset = curOffset
			}
		}
		if readErr != nil {
			break
		}
	}

	if len(modelsByStep) == 0 {
		modelsByStep = nil
	}
	return transcriptScanResult{
		modelsByStep: modelsByStep,
		sealedOffset: sealedOffset,
		sealedModel:  sealedModel,
		fileSize:     tSize,
		fileModNS:    tModNS,
	}
}

func scanTranscriptStepModels(conversationsDir, id string) map[int]string {
	return scanTranscriptStepModelsIncremental(conversationsDir, id, 0, math.MaxInt64, "").modelsByStep
}

func resolveUsageStepModel(transcriptModel, genModel, latestGenModel, lastPlannerModel, defaultModel string) string {
	if transcriptModel != "" {
		return transcriptModel
	}
	candGen := genModel
	if candGen == "" {
		candGen = latestGenModel
	}
	// Context compaction (CHECKPOINT) steps carry SQLite usage stats without a
	// PLANNER_RESPONSE entry in transcript.jsonl. If gen_metadata only has a bare
	// base ID (e.g. "gemini-4-neon") while the active planner model is effort-qualified
	// for the same base model ("gemini-4-neon-xhigh"), inherit the active effort suffix.
	if lastPlannerModel != "" {
		if candGen == "" {
			return lastPlannerModel
		}
		if inferEffortFromModelID(candGen, nil) == "" &&
			inferEffortFromModelID(lastPlannerModel, nil) != "" &&
			strings.EqualFold(antigravityBaseModelID(lastPlannerModel), antigravityBaseModelID(candGen)) {
			return lastPlannerModel
		}
	}
	if candGen != "" {
		return candGen
	}
	if normDef := normalizeAntigravityDisplayModel(defaultModel); normDef != "" {
		return normDef
	}
	return "antigravity-default"
}

type slotAggKey struct {
	slot15m int64
	model   string
}

func bucketsToMap(buckets []convSlotBucket) map[slotAggKey]*convSlotBucket {
	out := make(map[slotAggKey]*convSlotBucket, len(buckets))
	for _, b := range buckets {
		cp := b
		sk := slotAggKey{slot15m: b.Slot15m, model: b.Model}
		if existing := out[sk]; existing != nil {
			existing.Calls += cp.Calls
			existing.Input += cp.Input
			existing.Output += cp.Output
			existing.CacheRead += cp.CacheRead
			existing.CacheWrite += cp.CacheWrite
			existing.Reasoning += cp.Reasoning
		} else {
			out[sk] = &cp
		}
	}
	return out
}

func mapToSortedBuckets(agg map[slotAggKey]*convSlotBucket) []convSlotBucket {
	if len(agg) == 0 {
		return nil
	}
	buckets := make([]convSlotBucket, 0, len(agg))
	for _, b := range agg {
		buckets = append(buckets, *b)
	}
	sort.Slice(buckets, func(i, j int) bool {
		if buckets[i].Slot15m != buckets[j].Slot15m {
			return buckets[i].Slot15m < buckets[j].Slot15m
		}
		return buckets[i].Model < buckets[j].Model
	})
	return buckets
}

func addUsageToBucketMap(agg map[slotAggKey]*convSlotBucket, slot int64, model string, stats usageStats) {
	sk := slotAggKey{slot15m: slot, model: model}
	b := agg[sk]
	if b == nil {
		b = &convSlotBucket{Slot15m: slot, Model: model}
		agg[sk] = b
	}
	b.Calls++
	b.Input += stats.input
	b.Output += stats.output
	b.CacheRead += stats.cacheRead
	b.CacheWrite += stats.cacheWrite
	b.Reasoning += stats.thinking
}

func scanConversationUsageEntryIncremental(
	ctx context.Context,
	dbPath, id, defaultModel string,
	modTime time.Time,
	fileSize int64,
	walModNS, walSize int64,
	prev cachedConvEntry,
	hasPrev bool,
) (cachedConvEntry, bool) {
	normDefaultModel := normalizeAntigravityDisplayModel(defaultModel)
	entry := cachedConvEntry{
		ModUnixNano: modTime.UnixNano(),
		Size:        fileSize,
		WalModNS:    walModNS,
		WalSize:     walSize,
		UpdatedUnix: modTime.Unix(),
	}
	db, err := openNative(dbPath)
	if err != nil {
		return entry, false
	}
	defer db.Close()

	// Verify whether previous incremental watermark is still valid against this DB.
	incremental := hasPrev && prev.NextStepIdx > 0 && fileSize >= prev.Size
	if incremental {
		var maxStepIdx int64 = -1
		if err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(idx), -1) FROM steps`).Scan(&maxStepIdx); err != nil || maxStepIdx+1 < prev.NextStepIdx {
			incremental = false
		}
	}

	startStepIdx := int64(0)
	startGenIdx := int64(0)
	startTranscriptOffset := int64(0)
	prevPlannerModel := ""
	currentGenModel := ""
	var sealedAgg map[slotAggKey]*convSlotBucket
	var maxStepUnix int64
	var lastModel string

	if incremental {
		startStepIdx = prev.NextStepIdx
		startGenIdx = prev.NextGenIdx
		startTranscriptOffset = prev.TranscriptOffset
		prevPlannerModel = prev.LastPlannerModel
		currentGenModel = prev.CurrentGenModel
		sealedAgg = bucketsToMap(prev.Buckets)
		maxStepUnix = prev.UpdatedUnix
		lastModel = prev.Model
	} else {
		sealedAgg = map[slotAggKey]*convSlotBucket{}
	}

	type idxModel struct {
		idx   int64
		model string
	}
	var genModels []idxModel
	newNextGenIdx := startGenIdx
	latestGenModel := currentGenModel
	genRows, gErr := db.QueryContext(ctx, `SELECT idx, data FROM gen_metadata WHERE idx >= ? ORDER BY idx ASC`, startGenIdx)
	if gErr == nil {
		for genRows.Next() {
			var idx int64
			var blob []byte
			if genRows.Scan(&idx, &blob) != nil {
				continue
			}
			if idx+1 > newNextGenIdx {
				newNextGenIdx = idx + 1
			}
			if len(blob) == 0 {
				continue
			}
			fields, _, e := wireFields(blob)
			if e != nil {
				continue
			}
			var responseModel, displayModel, m3Model string
			if cmRaw := field(fields, 1); len(cmRaw) > 0 {
				if cm, _, ce := wireFields(cmRaw); ce == nil {
					responseModel = strings.TrimSpace(string(field(cm, 19)))
					displayModel = strings.TrimSpace(string(field(cm, 21)))
				}
			}
			if meta3Raw := field(fields, 3); len(meta3Raw) > 0 {
				if m3, _, me := wireFields(meta3Raw); me == nil {
					m3Model = strings.TrimSpace(string(field(m3, 28)))
				}
			}
			if m := resolveGenMetadataModel(m3Model, responseModel, displayModel); m != "" {
				genModels = append(genModels, idxModel{idx: idx, model: m})
				latestGenModel = m
			}
		}
		genRows.Close()
	}

	type deltaStep struct {
		idx      int64
		stepUnix int64
		stats    usageStats
		genModel string
		sealed   bool
	}
	var deltaSteps []deltaStep

	rows, qErr := db.QueryContext(
		ctx,
		`SELECT idx, status, metadata, CASE WHEN length(metadata) > 0 THEN NULL ELSE step_payload END FROM steps WHERE idx >= ? ORDER BY idx ASC`,
		startStepIdx,
	)
	if qErr != nil {
		return entry, false
	}
	defer rows.Close()

	genCursor := 0
	if incremental && len(genModels) > 0 {
		// New incremental steps belong to the newly appended generation(s); advance to latest if idx space diverges.
		currentGenModel = genModels[0].model
	}
	newNextStepIdx := startStepIdx
	canSeal := true

	for rows.Next() {
		var idx int64
		var status int
		var metaBlob, payloadBlob []byte
		if rows.Scan(&idx, &status, &metaBlob, &payloadBlob) != nil {
			continue
		}
		if len(metaBlob) == 0 && len(payloadBlob) > 0 {
			if pf, _, e := wireFields(payloadBlob); e == nil {
				metaBlob = field(pf, 5)
			}
		}

		var mf map[protowire.Number][][]byte
		var hasUsage bool
		var stats usageStats
		if len(metaBlob) > 0 {
			var e error
			mf, _, e = wireFields(metaBlob)
			if e == nil {
				stats, hasUsage = decodeModelUsageStats(field(mf, 9))
			}
		}

		if canSeal {
			if hasUsage || isTerminalStepStatus(status) {
				if idx+1 > newNextStepIdx {
					newNextStepIdx = idx + 1
				}
			} else {
				canSeal = false
			}
		}

		if !hasUsage {
			continue
		}

		stepUnix := modTime.Unix()
		if rawTS := field(mf, 1); len(rawTS) > 0 {
			if _, tsNums, te := wireFields(rawTS); te == nil && int64(tsNums[1]) > 0 {
				stepUnix = int64(tsNums[1])
			}
		}
		if stepUnix > maxStepUnix {
			maxStepUnix = stepUnix
		}

		for genCursor < len(genModels) && genModels[genCursor].idx <= idx {
			currentGenModel = genModels[genCursor].model
			genCursor++
		}
		stepGen := currentGenModel
		if stepGen == "" {
			stepGen = latestGenModel
		}
		deltaSteps = append(deltaSteps, deltaStep{
			idx:      idx,
			stepUnix: stepUnix,
			stats:    stats,
			genModel: stepGen,
			sealed:   canSeal,
		})
	}
	if err := rows.Err(); err != nil {
		return entry, false
	}

	// Only stream newly appended bytes of transcript.jsonl starting at startTranscriptOffset.
	tScan := scanTranscriptStepModelsIncremental(
		filepath.Dir(dbPath),
		id,
		startTranscriptOffset,
		newNextStepIdx,
		prevPlannerModel,
	)

	tailAgg := map[slotAggKey]*convSlotBucket{}
	activePlannerModel := prevPlannerModel
	sealedPlannerModel := tScan.sealedModel
	for _, ds := range deltaSteps {
		tModel := ""
		if tScan.modelsByStep != nil {
			tModel = tScan.modelsByStep[int(ds.idx)]
		}
		if tModel != "" {
			activePlannerModel = tModel
			if ds.sealed {
				sealedPlannerModel = tModel
			}
		}
		stepModel := resolveUsageStepModel(tModel, ds.genModel, latestGenModel, activePlannerModel, normDefaultModel)
		lastModel = stepModel

		slot := ds.stepUnix / 900
		if ds.sealed {
			addUsageToBucketMap(sealedAgg, slot, stepModel, ds.stats)
		} else {
			addUsageToBucketMap(tailAgg, slot, stepModel, ds.stats)
		}
	}

	if maxStepUnix > entry.UpdatedUnix {
		entry.UpdatedUnix = maxStepUnix
	}
	if lastModel != "" {
		entry.Model = lastModel
	} else if latestGenModel != "" {
		entry.Model = latestGenModel
	} else {
		entry.Model = normDefaultModel
	}

	entry.NextStepIdx = newNextStepIdx
	if canSeal {
		entry.NextGenIdx = newNextGenIdx
		if latestGenModel != "" {
			entry.CurrentGenModel = latestGenModel
		} else {
			entry.CurrentGenModel = currentGenModel
		}
	} else {
		entry.NextGenIdx = startGenIdx
		if incremental {
			entry.CurrentGenModel = prev.CurrentGenModel
		}
	}
	entry.LastPlannerModel = sealedPlannerModel
	entry.TranscriptOffset = tScan.sealedOffset
	entry.TranscriptSize = tScan.fileSize
	entry.TranscriptModNS = tScan.fileModNS
	entry.Buckets = mapToSortedBuckets(sealedAgg)
	entry.TailBuckets = mapToSortedBuckets(tailAgg)
	return entry, true
}

func scanConversationUsageEntry(ctx context.Context, dbPath, id, defaultModel string, modTime time.Time, fileSize int64) (cachedConvEntry, bool) {
	walSize, walModNS := statOptionalFile(dbPath + "-wal")
	return scanConversationUsageEntryIncremental(ctx, dbPath, id, defaultModel, modTime, fileSize, walModNS, walSize, cachedConvEntry{}, false)
}

func collectConversationFiles(home string) map[string]struct {
	path string
	info os.FileInfo
} {
	found := map[string]struct {
		path string
		info os.FileInfo
	}{}
	dirs := []string{
		filepath.Join(home, ".gemini", "antigravity-cli", "conversations"),
		filepath.Join(home, ".gemini", "antigravity", "conversations"),
	}
	for _, d := range dirs {
		entries, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".db") {
				continue
			}
			id := strings.TrimSuffix(e.Name(), ".db")
			if !validID(id) {
				continue
			}
			info, sErr := e.Info()
			if sErr != nil || !info.Mode().IsRegular() {
				continue
			}
			full := filepath.Join(d, e.Name())
			if prev, exists := found[id]; exists && !info.ModTime().After(prev.info.ModTime()) {
				continue
			}
			found[id] = struct {
				path string
				info os.FileInfo
			}{path: full, info: info}
		}
	}
	return found
}

func readUsageSummaryWithCache(ctx context.Context, home string, sinceMs, untilMs int64, posixPaths bool, cache map[string]cachedConvEntry) (map[string]any, bool, error) {
	defaultModel := normalizeAntigravityDisplayModel(readDefaultModelForHome(home))
	catalogMeta := loadConversationSummariesMap(ctx, home, posixPaths)
	convFiles := collectConversationFiles(home)

	dirty := false
	present := make(map[string]bool, len(convFiles))

	globalSlots := map[slotAggKey]*convSlotBucket{}

	type sessionSummary struct {
		id         string
		title      string
		workspace  string
		model      string
		updatedAt  int64
		calls      int64
		input      int64
		output     int64
		cacheRead  int64
		cacheWrite int64
		reasoning  int64
		total      int64
	}
	var sessions []sessionSummary

	for id, cf := range convFiles {
		if ctx.Err() != nil {
			return nil, dirty, ctx.Err()
		}
		present[id] = true
		walSize, walModNS := statOptionalFile(cf.path + "-wal")
		tSize, tModNS := statOptionalFile(transcriptLogPath(filepath.Dir(cf.path), id))

		entry, hit := cache[id]
		dbUnchanged := hit &&
			entry.ModUnixNano == cf.info.ModTime().UnixNano() &&
			entry.Size == cf.info.Size() &&
			entry.WalSize == walSize &&
			entry.WalModNS == walModNS &&
			entry.TranscriptSize == tSize &&
			entry.TranscriptModNS == tModNS
		if !dbUnchanged {
			scanned, ok := scanConversationUsageEntryIncremental(
				ctx,
				cf.path,
				id,
				defaultModel,
				cf.info.ModTime().UTC(),
				cf.info.Size(),
				walModNS,
				walSize,
				entry,
				hit,
			)
			if !ok {
				continue
			}
			entry = scanned
			cache[id] = entry
			dirty = true
		}
		if len(entry.Buckets) == 0 && len(entry.TailBuckets) == 0 {
			continue
		}

		var entryOverallMaxSlot int64
		for _, b := range entry.Buckets {
			if b.Slot15m > entryOverallMaxSlot {
				entryOverallMaxSlot = b.Slot15m
			}
		}
		for _, b := range entry.TailBuckets {
			if b.Slot15m > entryOverallMaxSlot {
				entryOverallMaxSlot = b.Slot15m
			}
		}

		var sCalls, sIn, sOut, sCR, sCW, sReason int64
		var sModel string
		var sMaxSlot int64
		consumeBuckets := func(list []convSlotBucket) {
			for _, b := range list {
				slotStartMs := b.Slot15m * 900 * 1000
				slotEndMs := (b.Slot15m + 1) * 900 * 1000
				if sinceMs > 0 && slotEndMs <= sinceMs {
					continue
				}
				if untilMs > 0 && slotStartMs >= untilMs {
					continue
				}
				tot := b.Input + b.Output + b.CacheRead + b.CacheWrite
				if tot <= 0 && b.Calls <= 0 {
					continue
				}

				sk := slotAggKey{slot15m: b.Slot15m, model: b.Model}
				gb := globalSlots[sk]
				if gb == nil {
					gb = &convSlotBucket{Slot15m: b.Slot15m, Model: b.Model}
					globalSlots[sk] = gb
				}
				gb.Calls += b.Calls
				gb.Input += b.Input
				gb.Output += b.Output
				gb.CacheRead += b.CacheRead
				gb.CacheWrite += b.CacheWrite
				gb.Reasoning += b.Reasoning

				sCalls += b.Calls
				sIn += b.Input
				sOut += b.Output
				sCR += b.CacheRead
				sCW += b.CacheWrite
				sReason += b.Reasoning
				if b.Slot15m >= sMaxSlot {
					sMaxSlot = b.Slot15m
					sModel = b.Model
				}
			}
		}
		consumeBuckets(entry.Buckets)
		consumeBuckets(entry.TailBuckets)

		sTot := sIn + sOut + sCR + sCW
		if sTot <= 0 && sCalls <= 0 {
			continue
		}
		if entry.Model != "" && (sModel == "" || sMaxSlot == entryOverallMaxSlot) {
			sModel = entry.Model
		}
		meta := catalogMeta[id]
		updated := entry.UpdatedUnix
		if sMaxSlot*900 > updated {
			updated = sMaxSlot * 900
		}
		sessions = append(sessions, sessionSummary{
			id:         id,
			title:      meta.title,
			workspace:  meta.workspace,
			model:      sModel,
			updatedAt:  updated,
			calls:      sCalls,
			input:      sIn,
			output:     sOut,
			cacheRead:  sCR,
			cacheWrite: sCW,
			reasoning:  sReason,
			total:      sTot,
		})
	}

	for cachedID := range cache {
		if !present[cachedID] {
			delete(cache, cachedID)
			dirty = true
		}
	}

	slotList := make([]map[string]any, 0, len(globalSlots))
	keys := make([]slotAggKey, 0, len(globalSlots))
	for k := range globalSlots {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].slot15m != keys[j].slot15m {
			return keys[i].slot15m < keys[j].slot15m
		}
		return keys[i].model < keys[j].model
	})
	for _, k := range keys {
		b := globalSlots[k]
		slotList = append(slotList, map[string]any{
			"slot_15m":    b.Slot15m,
			"model":       b.Model,
			"calls":       b.Calls,
			"input":       b.Input,
			"output":      b.Output,
			"cache_read":  b.CacheRead,
			"cache_write": b.CacheWrite,
			"reasoning":   b.Reasoning,
		})
	}

	sort.Slice(sessions, func(i, j int) bool {
		if sessions[i].total != sessions[j].total {
			return sessions[i].total > sessions[j].total
		}
		return sessions[i].updatedAt > sessions[j].updatedAt
	})
	activeSessions := len(sessions)
	if len(sessions) > 50 {
		sessions = sessions[:50]
	}
	sessionRows := make([]map[string]any, 0, len(sessions))
	for _, s := range sessions {
		sessionRows = append(sessionRows, map[string]any{
			"session_id":  s.id,
			"title":       s.title,
			"workspace":   s.workspace,
			"model":       s.model,
			"updated_at":  time.Unix(s.updatedAt, 0).UTC().Format(time.RFC3339),
			"calls":       s.calls,
			"input":       s.input,
			"output":      s.output,
			"cache_read":  s.cacheRead,
			"cache_write": s.cacheWrite,
			"reasoning":   s.reasoning,
			"total":       s.total,
		})
	}

	return map[string]any{
		"provider":        "antigravity",
		"slots":           slotList,
		"sessions":        sessionRows,
		"active_sessions": activeSessions,
	}, dirty, nil
}

func readHelperUsageSummary(ctx context.Context, home string, sinceMs, untilMs int64) (map[string]any, error) {
	cacheDir := filepath.Join(home, ".cache", "astrorder")
	cachePath := filepath.Join(cacheDir, "agy-usage-cache-v2.json")
	dc := diskUsageCache{Version: usageCacheVersion, Entries: map[string]cachedConvEntry{}}
	if raw, err := os.ReadFile(cachePath); err == nil {
		var loaded diskUsageCache
		if json.Unmarshal(raw, &loaded) == nil && loaded.Version == usageCacheVersion && loaded.Entries != nil {
			dc.Entries = loaded.Entries
		}
	}

	res, dirty, err := readUsageSummaryWithCache(ctx, home, sinceMs, untilMs, true, dc.Entries)
	if err != nil {
		return nil, err
	}
	if dirty {
		if mkErr := os.MkdirAll(cacheDir, 0o700); mkErr == nil {
			if encoded, mErr := json.Marshal(dc); mErr == nil {
				tmpFile, tErr := os.CreateTemp(cacheDir, ".agy-usage-*.tmp")
				if tErr == nil {
					tmpName := tmpFile.Name()
					_, wErr := tmpFile.Write(encoded)
					cErr := tmpFile.Close()
					if wErr == nil && cErr == nil {
						_ = os.Chmod(tmpName, 0o600)
						if os.Rename(tmpName, cachePath) == nil {
							_ = os.Remove(filepath.Join(cacheDir, "agy-usage-cache-v1.json"))
						}
					} else {
						_ = os.Remove(tmpName)
					}
				}
			}
		}
	}
	return res, nil
}

func (a *Adapter) readUsageSummary(ctx context.Context, sinceMs, untilMs int64) (map[string]any, error) {
	if a.remoteHelper != nil {
		return a.remoteHelper(ctx, map[string]any{
			"domain":   "antigravity",
			"action":   "usage_summary",
			"since_ms": sinceMs,
			"until_ms": untilMs,
		})
	}
	a.usageCacheMu.Lock()
	if a.usageCache == nil {
		a.usageCache = map[string]cachedConvEntry{}
	}
	localCopy := make(map[string]cachedConvEntry, len(a.usageCache))
	for k, v := range a.usageCache {
		localCopy[k] = v
	}
	a.usageCacheMu.Unlock()

	res, dirty, err := readUsageSummaryWithCache(ctx, a.config.Home, sinceMs, untilMs, false, localCopy)
	if err != nil {
		return nil, err
	}
	if dirty {
		a.usageCacheMu.Lock()
		a.usageCache = localCopy
		a.usageCacheMu.Unlock()
	}
	return res, nil
}
