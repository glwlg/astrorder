package antigravity

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	core "astrorder.dev/session-daemon/internal/runtime"
)

func TestUsageSummaryAggregatesStepsBySlotAndCachesIncrementally(t *testing.T) {
	home := t.TempDir()
	cliDir := filepath.Join(home, ".gemini", "antigravity-cli")
	convDir := filepath.Join(cliDir, "conversations")
	if err := os.MkdirAll(convDir, 0o700); err != nil {
		t.Fatal(err)
	}

	id := "66666666-6666-4666-8666-666666666666"
	sumDB, err := sql.Open("sqlite", filepath.Join(cliDir, "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sumDB.Exec(`
		CREATE TABLE conversation_summaries(conversation_id TEXT PRIMARY KEY, title TEXT, workspace_uris TEXT, killed INTEGER);
		INSERT INTO conversation_summaries VALUES(?, 'A2 操作审计迁移', '["file:///home/fixture/workspace/ExampleProject"]', 0);
	`, id); err != nil {
		t.Fatal(err)
	}
	sumDB.Close()

	logsDir := filepath.Join(cliDir, "brain", id, ".system_generated", "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	tLine1, _ := json.Marshal(map[string]any{"step_index": 1, "type": "PLANNER_RESPONSE", "model": "gemini-4-carbon"})
	tLine2, _ := json.Marshal(map[string]any{"step_index": 2, "type": "PLANNER_RESPONSE", "model": "gemini-4-carbon-high"})
	if err := os.WriteFile(filepath.Join(logsDir, "transcript.jsonl"), append(append(tLine1, '\n'), append(tLine2, '\n')...), 0o600); err != nil {
		t.Fatal(err)
	}

	day1 := time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC).Unix()
	day2 := time.Date(2026, 11, 18, 8, 30, 0, 0, time.UTC).Unix()

	makeStepMeta := func(unixSec int64, inTok, outTok, cacheRead, thinking uint64) []byte {
		ts := pbVarint(1, uint64(unixSec))
		u := append(pbVarint(2, inTok), pbVarint(3, outTok)...)
		u = append(u, pbVarint(5, cacheRead)...)
		u = append(u, pbVarint(10, thinking)...)
		return append(pbBytes(1, ts), pbBytes(9, u)...)
	}

	convDB, err := sql.Open("sqlite", filepath.Join(convDir, id+".db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := convDB.Exec(`
		CREATE TABLE steps(idx INTEGER PRIMARY KEY,step_type INTEGER,status INTEGER,step_format INTEGER,step_payload BLOB,metadata BLOB);
		CREATE TABLE gen_metadata(idx INTEGER PRIMARY KEY,data BLOB,size INTEGER);
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := convDB.Exec(`INSERT INTO steps VALUES(1,15,3,0,?,?)`, pbVarint(1, 15), makeStepMeta(day1, 2000, 300, 8000, 100)); err != nil {
		t.Fatal(err)
	}
	if _, err := convDB.Exec(`INSERT INTO steps VALUES(2,15,3,0,?,?)`, pbVarint(1, 15), makeStepMeta(day2, 5000, 700, 15000, 250)); err != nil {
		t.Fatal(err)
	}
	convDB.Close()

	// 1. All-time summary includes both steps across both models without double counting.
	allRes, err := ExecuteHelper(context.Background(), map[string]any{
		"domain": "antigravity",
		"action": "usage_summary",
		"home":   home,
	})
	if err != nil {
		t.Fatal(err)
	}
	slots := normalizeMapSlice(allRes["slots"])
	if len(slots) != 2 {
		t.Fatalf("expected 2 model/time slots, got %+v", slots)
	}
	sessions := normalizeMapSlice(allRes["sessions"])
	if len(sessions) != 1 || sessions[0]["title"] != "A2 操作审计迁移" || sessions[0]["total"] != int64(31000) || sessions[0]["calls"] != int64(2) {
		t.Fatalf("unexpected session summary: %+v", sessions)
	}

	// 2. Filtered summary (only day 2) uses cached buckets and returns only day 2's 20,700 tokens!
	sinceDay2 := time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC).UnixMilli()
	day2Res, err := ExecuteHelper(context.Background(), map[string]any{
		"domain":   "antigravity",
		"action":   "usage_summary",
		"home":     home,
		"since_ms": sinceDay2,
	})
	if err != nil {
		t.Fatal(err)
	}
	day2Slots := normalizeMapSlice(day2Res["slots"])
	if len(day2Slots) != 1 || day2Slots[0]["model"] != "gemini-4-carbon-high" {
		t.Fatalf("expected only day 2 gemini-4-carbon-high slot, got %+v", day2Slots)
	}
	day2Sessions := normalizeMapSlice(day2Res["sessions"])
	if len(day2Sessions) != 1 || day2Sessions[0]["total"] != int64(20700) {
		t.Fatalf("expected 20700 tokens on day 2, got %+v", day2Sessions)
	}
}

func TestAdapterQueryReadsRequestParamsForUsageSummaryAndSessionUsage(t *testing.T) {
	home := t.TempDir()
	desktopDir := filepath.Join(home, ".gemini", "antigravity")
	cliDir := filepath.Join(home, ".gemini", "antigravity-cli")
	desktopConvDir := filepath.Join(desktopDir, "conversations")
	cliConvDir := filepath.Join(cliDir, "conversations")
	if err := os.MkdirAll(desktopConvDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cliConvDir, 0o700); err != nil {
		t.Fatal(err)
	}

	cliID := "77777777-7777-4777-8777-777777777771"
	desktopID := "88888888-8888-4888-8888-888888888882"

	// Desktop summary DB supplies metadata for desktop-only sessions, while CLI DB overrides duplicates.
	desktopSumDB, err := sql.Open("sqlite", filepath.Join(desktopDir, "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := desktopSumDB.Exec(`CREATE TABLE conversation_summaries(conversation_id TEXT PRIMARY KEY, title TEXT, workspace_uris TEXT, killed INTEGER)`); err != nil {
		t.Fatal(err)
	}
	if _, err := desktopSumDB.Exec(`INSERT INTO conversation_summaries VALUES(?, 'Desktop 会话标题', '["file:///home/fixture/desktop-proj"]', 0)`, desktopID); err != nil {
		t.Fatal(err)
	}
	if _, err := desktopSumDB.Exec(`INSERT INTO conversation_summaries VALUES(?, '将被 CLI 覆盖', '["file:///home/fixture/stale"]', 0)`, cliID); err != nil {
		t.Fatal(err)
	}
	desktopSumDB.Close()

	cliSumDB, err := sql.Open("sqlite", filepath.Join(cliDir, "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cliSumDB.Exec(`
		CREATE TABLE conversation_summaries(conversation_id TEXT PRIMARY KEY, title TEXT, workspace_uris TEXT, killed INTEGER);
		INSERT INTO conversation_summaries VALUES(?, 'CLI 会话标题', '["file:///home/fixture/cli-proj"]', 0);
	`, cliID); err != nil {
		t.Fatal(err)
	}
	cliSumDB.Close()

	makeStepMeta := func(unixSec int64, inTok, outTok, cacheRead uint64) []byte {
		ts := pbVarint(1, uint64(unixSec))
		u := append(pbVarint(2, inTok), pbVarint(3, outTok)...)
		u = append(u, pbVarint(5, cacheRead)...)
		return append(pbBytes(1, ts), pbBytes(9, u)...)
	}
	day1 := time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC).Unix()
	day2 := time.Date(2026, 11, 18, 8, 30, 0, 0, time.UTC).Unix()

	cliDB, err := sql.Open("sqlite", filepath.Join(cliConvDir, cliID+".db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cliDB.Exec(`
		CREATE TABLE steps(idx INTEGER PRIMARY KEY,step_type INTEGER,status INTEGER,step_format INTEGER,step_payload BLOB,metadata BLOB);
		CREATE TABLE gen_metadata(idx INTEGER PRIMARY KEY,data BLOB,size INTEGER);
	`); err != nil {
		t.Fatal(err)
	}
	if _, err := cliDB.Exec(`INSERT INTO steps VALUES(1,15,3,0,?,?)`, pbVarint(1, 15), makeStepMeta(day1, 2000, 300, 8000)); err != nil {
		t.Fatal(err)
	}
	if _, err := cliDB.Exec(`INSERT INTO steps VALUES(2,15,3,0,?,?)`, pbVarint(1, 15), makeStepMeta(day2, 5000, 700, 15000)); err != nil {
		t.Fatal(err)
	}
	cliDB.Close()

	deskDB, err := sql.Open("sqlite", filepath.Join(desktopConvDir, desktopID+".db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := deskDB.Exec(`
		CREATE TABLE steps(idx INTEGER PRIMARY KEY,step_type INTEGER,status INTEGER,step_format INTEGER,step_payload BLOB,metadata BLOB);
		CREATE TABLE gen_metadata(idx INTEGER PRIMARY KEY,data BLOB,size INTEGER);
		INSERT INTO steps VALUES(1,15,3,0,?,?);
	`, pbVarint(1, 15), makeStepMeta(day2, 1000, 200, 3000)); err != nil {
		t.Fatal(err)
	}
	deskDB.Close()

	adapter := New(Config{Home: home})
	sinceDay2 := time.Date(2026, 11, 18, 0, 0, 0, 0, time.UTC).UnixMilli()

	// Call Adapter.Query in the exact structure produced by grpcapi.translateNativeQuery.
	summaryRes, err := adapter.Query(context.Background(), core.Request{
		AgentType: "antigravity",
		Action:    "runtime.request",
		Fields: map[string]any{
			"method": "usage.summary",
			"request_params": map[string]any{
				"since_ms": sinceDay2,
			},
		},
	})
	if err != nil {
		t.Fatalf("Adapter.Query(usage.summary) failed: %v", err)
	}
	sessions := normalizeMapSlice(summaryRes["sessions"])
	if len(sessions) != 2 {
		t.Fatalf("expected 2 day-2 sessions (cli + desktop), got %+v", sessions)
	}
	byID := map[string]map[string]any{}
	for _, s := range sessions {
		byID[str(s, "session_id")] = s
	}
	if byID[cliID]["title"] != "CLI 会话标题" || byID[cliID]["total"] != int64(20700) {
		t.Fatalf("expected CLI session filtered to day-2 20700 tokens, got %+v", byID[cliID])
	}
	if byID[desktopID]["title"] != "Desktop 会话标题" || byID[desktopID]["total"] != int64(4200) {
		t.Fatalf("expected desktop fallback title & 4200 tokens, got %+v", byID[desktopID])
	}

	// Verify session.usage also honors request_params["conversation_id"] and request_params["readonly"].
	sessUsage, err := adapter.Query(context.Background(), core.Request{
		AgentType: "antigravity",
		Action:    "runtime.request",
		Fields: map[string]any{
			"method": "session.usage",
			"request_params": map[string]any{
				"conversation_id": cliID,
				"readonly":        false,
			},
		},
	})
	if err != nil {
		t.Fatalf("Adapter.Query(session.usage) failed: %v", err)
	}
	if sessUsage["total_tokens"] != int64(31000) || sessUsage["context_available"] != true {
		t.Fatalf("unexpected session.usage via request_params: %+v", sessUsage)
	}
}

func makeTestStepMeta(unixSec int64, inTok, outTok, cacheRead, thinking uint64) []byte {
	ts := pbVarint(1, uint64(unixSec))
	u := append(pbVarint(2, inTok), pbVarint(3, outTok)...)
	u = append(u, pbVarint(5, cacheRead)...)
	u = append(u, pbVarint(10, thinking)...)
	return append(pbBytes(1, ts), pbBytes(9, u)...)
}

func TestUsageSummaryHandlesLargeTranscriptBeyond24MBAndIncrementalAppend(t *testing.T) {
	home := t.TempDir()
	cliDir := filepath.Join(home, ".gemini", "antigravity-cli")
	convDir := filepath.Join(cliDir, "conversations")
	if err := os.MkdirAll(convDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(home, ".cache", "astrorder")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	legacyCachePath := filepath.Join(cacheDir, "agy-usage-cache-v1.json")
	if err := os.WriteFile(legacyCachePath, []byte(`{"version":1,"entries":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	id := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	logsDir := filepath.Join(cliDir, "brain", id, ".system_generated", "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	tPath := filepath.Join(logsDir, "transcript.jsonl")

	// Build a >25 MB transcript.jsonl (exceeding the legacy 24 MB hard cap), including
	// a GENERIC tool output whose content mentions "PLANNER_RESPONSE" and "model" to
	// ensure header scanning never misattributes tool text.
	var tBuf bytes.Buffer
	pad := strings.Repeat("x", 64*1024)
	tBuf.WriteString(`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","model":"gemini-4-neon-xhigh"}` + "\n")
	tBuf.WriteString(`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","content":"literal \"PLANNER_RESPONSE\" \"model\":\"wrong-model\" ` + pad + `"}` + "\n")
	for i := 3; i <= 405; i++ {
		line, _ := json.Marshal(map[string]any{
			"step_index": i,
			"source":     "MODEL",
			"type":       "GENERIC",
			"status":     "DONE",
			"content":    pad,
		})
		tBuf.Write(line)
		tBuf.WriteByte('\n')
	}
	tBuf.WriteString(`{"step_index":406,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","model":"gemini-4-neon-xhigh"}` + "\n")
	if tBuf.Len() <= 25*1024*1024 {
		t.Fatalf("expected fixture transcript >25MB, got %d bytes", tBuf.Len())
	}
	initialTranscriptBytes := append([]byte(nil), tBuf.Bytes()...)
	if err := os.WriteFile(tPath, initialTranscriptBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	ts1 := time.Date(2026, 12, 8, 5, 0, 0, 0, time.UTC).Unix()
	convDBPath := filepath.Join(convDir, id+".db")
	db, err := sql.Open("sqlite", convDBPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		CREATE TABLE steps(idx INTEGER PRIMARY KEY,step_type INTEGER,status INTEGER,step_format INTEGER,step_payload BLOB,metadata BLOB);
		CREATE TABLE gen_metadata(idx INTEGER PRIMARY KEY,data BLOB,size INTEGER);
	`); err != nil {
		t.Fatal(err)
	}
	// gen_metadata carries bare cm[19]="gemini-4-neon" (no cm[21]) to prove transcript.jsonl >24MB supplied -xhigh.
	bareGen := pbBytes(1, pbStr(19, "gemini-4-neon"))
	if _, err := db.Exec(`INSERT INTO gen_metadata VALUES(0,?,?)`, bareGen, len(bareGen)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO steps VALUES(1,15,3,0,?,?)`, pbVarint(1, 15), makeTestStepMeta(ts1, 1000, 200, 3000, 50)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO steps VALUES(406,15,3,0,?,?)`, pbVarint(1, 15), makeTestStepMeta(ts1+60, 2000, 300, 5000, 80)); err != nil {
		t.Fatal(err)
	}
	db.Close()

	// 1. Initial scan reads >25MB transcript without dropping effort suffix, writes v2 cache, removes v1 cache.
	res1, err := ExecuteHelper(context.Background(), map[string]any{
		"domain": "antigravity",
		"action": "usage_summary",
		"home":   home,
	})
	if err != nil {
		t.Fatal(err)
	}
	slots1 := normalizeMapSlice(res1["slots"])
	if len(slots1) != 1 || slots1[0]["model"] != "gemini-4-neon-xhigh" || slots1[0]["calls"] != int64(2) {
		t.Fatalf("expected 1 gemini-4-neon-xhigh slot with 2 calls on >25MB transcript, got %+v", slots1)
	}
	sessions1 := normalizeMapSlice(res1["sessions"])
	if len(sessions1) != 1 || sessions1[0]["model"] != "gemini-4-neon-xhigh" || sessions1[0]["total"] != int64(11500) {
		t.Fatalf("unexpected initial session summary: %+v", sessions1)
	}
	if _, err := os.Stat(legacyCachePath); !os.IsNotExist(err) {
		t.Fatalf("expected legacy v1 cache file to be removed after v2 write")
	}

	rawCache, err := os.ReadFile(filepath.Join(cacheDir, "agy-usage-cache-v2.json"))
	if err != nil {
		t.Fatal(err)
	}
	var dc diskUsageCache
	if err := json.Unmarshal(rawCache, &dc); err != nil {
		t.Fatal(err)
	}
	ce := dc.Entries[id]
	if dc.Version != usageCacheVersion || ce.NextStepIdx != 407 || ce.TranscriptOffset != int64(len(initialTranscriptBytes)) {
		t.Fatalf("unexpected v2 cache watermark: ver=%d entry=%+v", dc.Version, ce)
	}

	// 2. Prove incremental seek: overwrite bytes [0..TranscriptOffset) with garbage of the exact same length,
	// then append a CHECKPOINT step (no model) and a new PLANNER_RESPONSE step.
	f, err := os.OpenFile(tPath, os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteAt(bytes.Repeat([]byte("Z"), 256), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, 2); err != nil {
		t.Fatal(err)
	}
	// Step 407 is a compaction CHECKPOINT (no "model" field); Step 408 is PLANNER_RESPONSE.
	if _, err := f.WriteString(`{"step_index":407,"source":"SYSTEM","type":"CHECKPOINT","status":"DONE"}` + "\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"step_index":408,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","model":"gemini-4-neon-xhigh"}` + "\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()

	db, err = sql.Open("sqlite", convDBPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO steps VALUES(407,23,3,0,?,?)`, pbVarint(1, 23), makeTestStepMeta(ts1+120, 500, 100, 4400, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO steps VALUES(408,15,3,0,?,?)`, pbVarint(1, 15), makeTestStepMeta(ts1+180, 1500, 500, 3000, 40)); err != nil {
		t.Fatal(err)
	}
	db.Close()

	res2, err := ExecuteHelper(context.Background(), map[string]any{
		"domain": "antigravity",
		"action": "usage_summary",
		"home":   home,
	})
	if err != nil {
		t.Fatal(err)
	}
	slots2 := normalizeMapSlice(res2["slots"])
	// CHECKPOINT step 407 must inherit gemini-4-neon-xhigh instead of leaking bare gemini-4-neon!
	if len(slots2) != 1 || slots2[0]["model"] != "gemini-4-neon-xhigh" || slots2[0]["calls"] != int64(4) {
		t.Fatalf("expected all 4 calls (including CHECKPOINT) under gemini-4-neon-xhigh, got %+v", slots2)
	}
	sessions2 := normalizeMapSlice(res2["sessions"])
	if len(sessions2) != 1 || sessions2[0]["total"] != int64(11500+5000+5000) || sessions2[0]["model"] != "gemini-4-neon-xhigh" {
		t.Fatalf("unexpected incremental session totals: %+v", sessions2)
	}
}

func TestUsageSummaryUnsealedRunningTailNoDoubleCountAndPartialTranscriptLine(t *testing.T) {
	home := t.TempDir()
	cliDir := filepath.Join(home, ".gemini", "antigravity-cli")
	convDir := filepath.Join(cliDir, "conversations")
	if err := os.MkdirAll(convDir, 0o700); err != nil {
		t.Fatal(err)
	}
	id := "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	logsDir := filepath.Join(cliDir, "brain", id, ".system_generated", "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	tPath := filepath.Join(logsDir, "transcript.jsonl")
	convDBPath := filepath.Join(convDir, id+".db")

	ts := time.Date(2026, 12, 8, 6, 0, 0, 0, time.UTC).Unix()
	db, err := sql.Open("sqlite", convDBPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		CREATE TABLE steps(idx INTEGER PRIMARY KEY,step_type INTEGER,status INTEGER,step_format INTEGER,step_payload BLOB,metadata BLOB);
		CREATE TABLE gen_metadata(idx INTEGER PRIMARY KEY,data BLOB,size INTEGER);
	`); err != nil {
		t.Fatal(err)
	}
	// idx=1 done (1000 tok), idx=2 RUNNING bg task (status=2, no usage), idx=3 done (2000 tok).
	if _, err := db.Exec(`INSERT INTO steps VALUES(1,15,3,0,?,?)`, pbVarint(1, 15), makeTestStepMeta(ts, 400, 100, 500, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO steps VALUES(2,132,2,0,?,?)`, pbVarint(1, 132), pbBytes(1, pbVarint(1, uint64(ts+5)))); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO steps VALUES(3,15,3,0,?,?)`, pbVarint(1, 15), makeTestStepMeta(ts+10, 800, 200, 1000, 0)); err != nil {
		t.Fatal(err)
	}
	db.Close()

	// Write complete lines 1-3 plus an incomplete partial line 4 (no trailing '\n').
	initialTranscript := strings.Join([]string{
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","model":"gemini-4-neon-xhigh"}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"RUNNING"}`,
		`{"step_index":3,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","model":"gemini-4-neon-xhigh"}`,
		`{"step_index":4,"source":"MODEL","type":"PLANNER_RESPONSE","model":"gemini-4-neon-high"`, // partial!
	}, "\n")
	if err := os.WriteFile(tPath, []byte(initialTranscript), 0o600); err != nil {
		t.Fatal(err)
	}

	cache := map[string]cachedConvEntry{}
	res1, _, err := readUsageSummaryWithCache(context.Background(), home, 0, 0, true, cache)
	if err != nil {
		t.Fatal(err)
	}
	sess1 := normalizeMapSlice(res1["sessions"])
	if len(sess1) != 1 || sess1[0]["total"] != int64(3000) || sess1[0]["calls"] != int64(2) {
		t.Fatalf("run 1 expected 3000 tokens / 2 calls, got %+v", sess1)
	}
	if cache[id].NextStepIdx != 2 || len(cache[id].Buckets) != 1 || len(cache[id].TailBuckets) != 1 {
		t.Fatalf("run 1 expected watermark paused at running step 2 with 1 sealed + 1 tail bucket, got %+v", cache[id])
	}

	// Run 2: step 2 still running; finish partial line 4 (with model switch to -high) & insert step 4 (3000 tok).
	db, err = sql.Open("sqlite", convDBPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO steps VALUES(4,15,3,0,?,?)`, pbVarint(1, 15), makeTestStepMeta(ts+20, 1000, 500, 1500, 0)); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err := os.WriteFile(tPath, []byte(initialTranscript+"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	res2, _, err := readUsageSummaryWithCache(context.Background(), home, 0, 0, true, cache)
	if err != nil {
		t.Fatal(err)
	}
	sess2 := normalizeMapSlice(res2["sessions"])
	if len(sess2) != 1 || sess2[0]["total"] != int64(6000) || sess2[0]["calls"] != int64(3) || sess2[0]["model"] != "gemini-4-neon-high" {
		t.Fatalf("run 2 expected exact 6000 tokens / 3 calls (zero double count) and model gemini-4-neon-high, got %+v", sess2)
	}

	// Run 3: mark step 2 DONE (status=3) -> tail folds cleanly into sealed Buckets, TailBuckets becomes empty.
	db, err = sql.Open("sqlite", convDBPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE steps SET status=3 WHERE idx=2`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	res3, _, err := readUsageSummaryWithCache(context.Background(), home, 0, 0, true, cache)
	if err != nil {
		t.Fatal(err)
	}
	sess3 := normalizeMapSlice(res3["sessions"])
	if len(sess3) != 1 || sess3[0]["total"] != int64(6000) || sess3[0]["calls"] != int64(3) || sess3[0]["model"] != "gemini-4-neon-high" {
		t.Fatalf("run 3 expected exact 6000 tokens / 3 calls after sealing, got %+v", sess3)
	}
	if cache[id].NextStepIdx != 5 || len(cache[id].TailBuckets) != 0 {
		t.Fatalf("run 3 expected full seal at NextStepIdx=5 and empty TailBuckets, got %+v", cache[id])
	}
}

func TestUsageSummaryGenMetadataDisplayNormalizationAndDBResetFallback(t *testing.T) {
	if got := resolveGenMetadataModel("gemini-4-neon-xhigh", "gemini-4-neon", "Gemini 4 Neon (XHigh)"); got != "gemini-4-neon-xhigh" {
		t.Fatalf("m3[28] effort model failed: %q", got)
	}
	if got := resolveGenMetadataModel("", "gemini-4-neon", "Gemini 4 Neon (XHigh)"); got != "gemini-4-neon-xhigh" {
		t.Fatalf("cm[19]+cm[21] effort merge failed: %q", got)
	}
	if got := resolveGenMetadataModel("", "", "Gemini 4 Neon (XHigh)"); got != "gemini-4-neon-xhigh" {
		t.Fatalf("display-only normalization failed: %q", got)
	}
	if got := resolveGenMetadataModel("", "claude-opus-4-6-thinking", "Claude Opus 4.6 (Thinking)"); got != "claude-opus-4-6-thinking" {
		t.Fatalf("non-effort display should preserve response model, got %q", got)
	}

	home := t.TempDir()
	cliDir := filepath.Join(home, ".gemini", "antigravity-cli")
	convDir := filepath.Join(cliDir, "conversations")
	if err := os.MkdirAll(convDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cliDir, "settings.json"), []byte(`{"model":"Gemini 4 Neon (XHigh)"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	id := "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	convDBPath := filepath.Join(convDir, id+".db")
	ts := time.Date(2026, 12, 8, 7, 0, 0, 0, time.UTC).Unix()

	// No transcript.jsonl at all: gen_metadata cm[19]+cm[21] must still resolve to gemini-4-neon-xhigh!
	db, err := sql.Open("sqlite", convDBPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		CREATE TABLE steps(idx INTEGER PRIMARY KEY,step_type INTEGER,status INTEGER,step_format INTEGER,step_payload BLOB,metadata BLOB);
		CREATE TABLE gen_metadata(idx INTEGER PRIMARY KEY,data BLOB,size INTEGER);
	`); err != nil {
		t.Fatal(err)
	}
	cm := append(pbStr(19, "gemini-4-neon"), pbStr(21, "Gemini 4 Neon (XHigh)")...)
	genBlob := pbBytes(1, cm)
	if _, err := db.Exec(`INSERT INTO gen_metadata VALUES(0,?,?)`, genBlob, len(genBlob)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO steps VALUES(1,15,5,0,?,?)`, pbVarint(1, 15), makeTestStepMeta(ts, 1000, 500, 2500, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO steps VALUES(2,15,3,0,?,?)`, pbVarint(1, 15), makeTestStepMeta(ts+30, 1000, 500, 2500, 0)); err != nil {
		t.Fatal(err)
	}
	db.Close()

	cache := map[string]cachedConvEntry{}
	res1, _, err := readUsageSummaryWithCache(context.Background(), home, 0, 0, true, cache)
	if err != nil {
		t.Fatal(err)
	}
	sess1 := normalizeMapSlice(res1["sessions"])
	if len(sess1) != 1 || sess1[0]["model"] != "gemini-4-neon-xhigh" || sess1[0]["total"] != int64(8000) {
		t.Fatalf("expected gemini-4-neon-xhigh from cm[19]+cm[21] without transcript, got %+v", sess1)
	}
	if nativeUsage, nErr := readNativeSessionUsage(context.Background(), home, id, false); nErr != nil || nativeUsage["model"] != "gemini-4-neon-xhigh" {
		t.Fatalf("expected readNativeSessionUsage to resolve gemini-4-neon-xhigh, got %+v err=%v", nativeUsage, nErr)
	}

	// Simulate DB rebuild/truncation (only step 1 with 1500 tokens): watermark must reset cleanly!
	if err := os.Remove(convDBPath); err != nil {
		t.Fatal(err)
	}
	db, err = sql.Open("sqlite", convDBPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		CREATE TABLE steps(idx INTEGER PRIMARY KEY,step_type INTEGER,status INTEGER,step_format INTEGER,step_payload BLOB,metadata BLOB);
		CREATE TABLE gen_metadata(idx INTEGER PRIMARY KEY,data BLOB,size INTEGER);
		INSERT INTO steps VALUES(1,15,3,0,?,?);
	`, pbVarint(1, 15), makeTestStepMeta(ts+60, 1000, 500, 0, 0)); err != nil {
		t.Fatal(err)
	}
	db.Close()

	res2, _, err := readUsageSummaryWithCache(context.Background(), home, 0, 0, true, cache)
	if err != nil {
		t.Fatal(err)
	}
	sess2 := normalizeMapSlice(res2["sessions"])
	if len(sess2) != 1 || sess2[0]["total"] != int64(1500) || sess2[0]["model"] != "gemini-4-neon-xhigh" {
		t.Fatalf("expected clean full rescan after DB truncation (1500 tok, normalized default model), got %+v", sess2)
	}
}
