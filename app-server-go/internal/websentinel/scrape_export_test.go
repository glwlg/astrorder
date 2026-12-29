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

	runOne := func(spu string, totalRows int) map[string]any {
		rows := make([]map[string]string, 0, totalRows)
		for i := 0; i < totalRows; i++ {
			rows = append(rows, map[string]string{
				"店铺":   "Lakora Garden",
				"区域":   "欧区",
				"SPU":  spu,
				"统计时间": fmt.Sprintf("2026-12-%02d", (i%28)+1),
				"曝光量":  fmt.Sprintf("%d", 1000+i),
			})
		}

		resCh := make(chan any, 1)
		errCh := make(chan error, 1)
		go func() {
			out, err := svc.InvokeCapability(context.Background(), "remote_scrape", map[string]any{
				"task_id":      "scrape_temu_1",
				"open_new_tab": true,
				"output_dir":   outDir,
				"params": map[string]any{
					"shop":   "Lakora Garden",
					"region": "欧区",
					"spu_id": spu,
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
				"task_id":   "scrape_temu_1",
				"task_name": "商品流量 抽屉明细采集",
				"params": map[string]any{
					"shop":   "Lakora Garden",
					"region": "欧区",
					"spu_id": spu,
				},
				"columns":   []any{"店铺", "区域", "SPU", "统计时间", "曝光量"},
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

	res1 := runOne("9957673282", 65)
	res2 := runOne("9957673283", 12)

	path1 := stringField(res1, "csv_path")
	path2 := stringField(res2, "csv_path")
	if path1 == "" || path2 == "" || path1 == path2 {
		t.Fatalf("expected two distinct per-SPU csv paths, got %q and %q", path1, path2)
	}
	if !strings.Contains(filepath.Base(path1), "Lakora_Garden_欧区_9957673282.csv") {
		t.Fatalf("unexpected filename for SPU 1: %q", filepath.Base(path1))
	}
	if !strings.Contains(filepath.Base(path2), "Lakora_Garden_欧区_9957673283.csv") {
		t.Fatalf("unexpected filename for SPU 2: %q", filepath.Base(path2))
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
			"id": "scrape_temu_1",
			"name": "商品流量 抽屉明细采集",
			"targetUrl": "https://agentseller-eu.temu.com/main/flux-analysis",
			"urlPattern": "https://agentseller-eu.temu.com/main/flux-analysis",
			"mode": "list",
			"paginationMode": "none",
			"inputParams": [
				{"id": "p1", "key": "shop", "label": "店铺", "defaultValue": "Lakora Garden"},
				{"id": "p2", "key": "spu_id", "label": "SPU ID", "defaultValue": "9957673282"}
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
	if summaries[0].ID != "scrape_temu_1" ||
		summaries[0].TargetURL != "https://agentseller-eu.temu.com/main/flux-analysis" ||
		!summaries[0].HasDetailTable ||
		len(summaries[0].InputParams) != 2 {
		t.Fatalf("unexpected task summary: %+v", summaries[0])
	}
}
