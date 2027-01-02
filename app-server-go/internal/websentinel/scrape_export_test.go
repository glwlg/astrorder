package websentinel

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRemoteScrapeExportsOneCSVFilePerParameterSetAndTrimsPreview(t *testing.T) {
	st := openTestStore(t)
	outDir := t.TempDir()
	svc := NewService(Options{
		Store:            st,
		DefaultWorkspace: outDir,
	})

	runOne := func(itemID string, totalRows int) map[string]any {
		rows := make([]map[string]string, 0, totalRows)
		for i := 0; i < totalRows; i++ {
			rows = append(rows, map[string]string{
				"账号":   "Demo Account",
				"区域":   "区域A",
				"条目ID": itemID,
				"统计时间": fmt.Sprintf("2026-12-%02d", (i%28)+1),
				"曝光量":  fmt.Sprintf("%d", 1000+i),
			})
		}

		resCh := make(chan any, 1)
		errCh := make(chan error, 1)
		go func() {
			out, err := svc.InvokeCapability(context.Background(), "remote_scrape", map[string]any{
				"task_id":      "scrape_demo_1",
				"open_new_tab": true,
				"output_dir":   outDir,
				"params": map[string]any{
					"account": "Demo Account",
					"region":  "区域A",
					"item_id": itemID,
				},
			})
			if err != nil {
				errCh <- err
				return
			}
			resCh <- out
		}()

		cmds := svc.PollCommands(context.Background(), 2*time.Second)
		if len(cmds) != 1 || cmds[0].Action != "run_scrape" {
			t.Fatalf("expected 1 run_scrape command, got %+v", cmds)
		}
		if err := svc.CompleteRemoteCommand(RemoteCommandResult{
			CommandID: cmds[0].ID,
			OK:        true,
			Data: map[string]any{
				"task_id":   "scrape_demo_1",
				"task_name": "报表数据 抽屉明细采集",
				"params": map[string]any{
					"account": "Demo Account",
					"region":  "区域A",
					"item_id": itemID,
				},
				"columns":   []any{"账号", "区域", "条目ID", "统计时间", "曝光量"},
				"rows":      rows,
				"row_count": len(rows),
			},
		}); err != nil {
			t.Fatalf("CompleteRemoteCommand failed: %v", err)
		}

		select {
		case err := <-errCh:
			t.Fatalf("remote_scrape returned error: %v", err)
		case raw := <-resCh:
			m, ok := raw.(map[string]any)
			if !ok {
				t.Fatalf("expected map result, got %T", raw)
			}
			return m
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for remote_scrape result")
		}
		return nil
	}

	res1 := runOne("ITEM-1001", 65)
	res2 := runOne("ITEM-1002", 12)

	path1 := stringField(res1, "csv_path")
	path2 := stringField(res2, "csv_path")
	if path1 == "" || path2 == "" || path1 == path2 {
		t.Fatalf("expected two distinct per-param csv paths, got %q and %q", path1, path2)
	}
	if !strings.Contains(filepath.Base(path1), "Demo_Account_ITEM-1001_区域A.csv") && !strings.Contains(filepath.Base(path1), "ITEM-1001") {
		t.Fatalf("unexpected filename for param set 1: %q", filepath.Base(path1))
	}
	if !strings.Contains(filepath.Base(path2), "Demo_Account_ITEM-1002_区域A.csv") && !strings.Contains(filepath.Base(path2), "ITEM-1002") {
		t.Fatalf("unexpected filename for param set 2: %q", filepath.Base(path2))
	}

	// Verify UTF-8 BOM + ALL 65 rows written to disk (NOT truncated!)
	raw1, err := os.ReadFile(path1)
	if err != nil {
		t.Fatalf("read exported csv1 failed: %v", err)
	}
	if !bytes.HasPrefix(raw1, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatal("expected UTF-8 BOM prefix on exported CSV for Windows Excel compatibility")
	}
	records, err := csv.NewReader(bytes.NewReader(raw1[3:])).ReadAll()
	if err != nil {
		t.Fatalf("parse exported csv1 failed: %v", err)
	}
	if len(records) != 66 { // 1 header + 65 data rows
		t.Fatalf("expected 66 CSV rows (header + 65 data), got %d", len(records))
	}

	// Inline response should preview first 50 rows with rows_preview_only=true while reporting row_count=65
	if res1["row_count"] != 65 {
		t.Fatalf("expected row_count=65, got %v", res1["row_count"])
	}
	if res1["rows_preview_only"] != true {
		t.Fatalf("expected rows_preview_only=true for 65-row scrape, got %v", res1["rows_preview_only"])
	}
	previewSlice, ok := res1["rows"].([]map[string]string)
	if !ok || len(previewSlice) != remoteScrapeInlinePreviewCap {
		t.Fatalf("expected %d preview rows, got %T len=%d", remoteScrapeInlinePreviewCap, res1["rows"], len(previewSlice))
	}

	// Smaller 12-row scrape should NOT set rows_preview_only
	if res2["rows_preview_only"] == true {
		t.Fatal("expected 12-row scrape not to be truncated")
	}
}

func TestListTasksFallsBackToSyncedConfigAndLiveExtension(t *testing.T) {
	st := openTestStore(t)
	svc := NewService(Options{Store: st})

	tasksJSON := json.RawMessage(`[
		{
			"id": "scrape_demo_1",
			"name": "报表数据 抽屉明细采集",
			"targetUrl": "https://portal.example.com/main/metrics",
			"urlPattern": "https://portal.example.com/main/metrics",
			"mode": "list",
			"paginationMode": "none",
			"inputParams": [
				{"id": "p1", "key": "account", "label": "账号", "defaultValue": "Demo Account"},
				{"id": "p2", "key": "item_id", "label": "条目ID", "defaultValue": "ITEM-1001"}
			],
			"detailEnrich": {
				"enabled": true,
				"detailTable": {"enabled": true}
			}
		}
	]`)
	if _, err := svc.SaveSyncedConfig(context.Background(), SaveSyncedConfigRequest{
		BaseRevision: 0,
		Settings:     map[string]any{},
		Rules:        json.RawMessage(`[]`),
		ScrapeTasks:  tasksJSON,
	}); err != nil {
		t.Fatalf("SaveSyncedConfig failed: %v", err)
	}

	out, err := svc.InvokeCapability(context.Background(), "list_tasks", nil)
	if err != nil {
		t.Fatalf("list_tasks failed: %v", err)
	}
	resMap := out.(map[string]any)
	if resMap["source"] != "synced_config" {
		t.Fatalf("expected source=synced_config when extension offline, got %v", resMap["source"])
	}
	summaries, ok := resMap["tasks"].([]SavedScrapeTaskSummary)
	if !ok || len(summaries) != 1 {
		t.Fatalf("expected 1 synced task summary, got %+v", resMap["tasks"])
	}
	if summaries[0].ID != "scrape_demo_1" ||
		summaries[0].TargetURL != "https://portal.example.com/main/metrics" ||
		!summaries[0].HasDetailTable ||
		len(summaries[0].InputParams) != 2 {
		t.Fatalf("unexpected task summary: %+v", summaries[0])
	}
}

func TestScrapeExportBlocksPathTraversalAndSymlinkEscape(t *testing.T) {
	st := openTestStore(t)
	parentDir := t.TempDir()
	workspaceDir := filepath.Join(parentDir, "workspace")
	outsideDir := filepath.Join(parentDir, "outside")
	if err := os.MkdirAll(workspaceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Create a symlink inside workspace pointing outside workspace.
	symlinkDir := filepath.Join(workspaceDir, "escape-link")
	if err := os.Symlink(outsideDir, symlinkDir); err != nil {
		t.Fatalf("create symlink dir: %v", err)
	}
	outsideFile := filepath.Join(outsideDir, "victim.csv")
	if err := os.WriteFile(outsideFile, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	symlinkFile := filepath.Join(workspaceDir, "victim-link.csv")
	if err := os.Symlink(outsideFile, symlinkFile); err != nil {
		t.Fatalf("create symlink file: %v", err)
	}

	svc := NewService(Options{
		Store:            st,
		DefaultWorkspace: workspaceDir,
	})

	sampleData := func() map[string]any {
		return map[string]any{
			"task_name": "test-export",
			"columns":   []any{"col1"},
			"rows":      []map[string]string{{"col1": "val1"}},
		}
	}

	// All traversal, absolute outside, symlink escape, and non-CSV targets MUST fail.
	badCases := []struct {
		name    string
		payload map[string]any
	}{
		{name: "relative_dotdot_output_path", payload: map[string]any{"output_path": "../outside/pwn.csv"}},
		{name: "nested_dotdot_output_path", payload: map[string]any{"output_path": "exports/../../outside/pwn.csv"}},
		{name: "backslash_dotdot_output_path", payload: map[string]any{"output_path": `..\..\outside\pwn.csv`}},
		{name: "absolute_outside_output_path", payload: map[string]any{"output_path": filepath.Join(outsideDir, "abs.csv")}},
		{name: "relative_dotdot_output_dir", payload: map[string]any{"output_dir": "../outside"}},
		{name: "absolute_outside_output_dir", payload: map[string]any{"output_dir": outsideDir}},
		{name: "symlink_dir_output_dir", payload: map[string]any{"output_dir": "escape-link"}},
		{name: "symlink_dir_output_path", payload: map[string]any{"output_path": "escape-link/pwn.csv"}},
		{name: "symlink_file_output_path", payload: map[string]any{"output_path": "victim-link.csv"}},
		{name: "non_csv_extension", payload: map[string]any{"output_path": "pwn.sh"}},
		{name: "hidden_dotfile", payload: map[string]any{"output_path": ".bashrc"}},
		{name: "null_byte_path", payload: map[string]any{"output_path": "bad\x00.csv"}},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			err := svc.exportRemoteScrapeResult(context.Background(), tc.payload, sampleData())
			if err == nil {
				t.Fatalf("expected exportRemoteScrapeResult to reject %s (%+v)", tc.name, tc.payload)
			}
			// Also verify remote_scrape capability rejects early before dispatching command.
			if _, capErr := svc.InvokeCapability(context.Background(), "remote_scrape", tc.payload); capErr == nil {
				t.Fatalf("expected remote_scrape capability to reject %s early", tc.name)
			}
		})
	}

	// Victim file outside workspace must remain untouched.
	gotVictim, err := os.ReadFile(outsideFile)
	if err != nil || string(gotVictim) != "original" {
		t.Fatalf("outside victim file was modified: %q err=%v", string(gotVictim), err)
	}
	entries, _ := os.ReadDir(outsideDir)
	if len(entries) != 1 || entries[0].Name() != "victim.csv" {
		t.Fatalf("unexpected files created in outsideDir: %+v", entries)
	}

	// Legitimate relative export inside workspace must succeed.
	okData := sampleData()
	if err := svc.exportRemoteScrapeResult(context.Background(), map[string]any{
		"output_dir":  "exports/2026-12-30",
		"output_path": "report",
	}, okData); err != nil {
		t.Fatalf("expected legitimate in-workspace export to succeed, got %v", err)
	}
	gotPath := stringField(okData, "csv_path")
	if !strings.HasSuffix(gotPath, filepath.Join("exports", "2026-12-30", "report.csv")) {
		t.Fatalf("unexpected exported csv_path: %q", gotPath)
	}
	if _, err := os.Stat(gotPath); err != nil {
		t.Fatalf("expected exported CSV file to exist at %q: %v", gotPath, err)
	}
}
