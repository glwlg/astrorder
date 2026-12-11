package browser

import (
	"context"
	"strings"
	"sync"
	"testing"
)

func TestParseKeyChord(t *testing.T) {
	spec, mods, err := parseKeyChord("Control+Shift+a")
	if err != nil {
		t.Fatalf("parseKeyChord failed: %v", err)
	}
	if spec.key != "a" || spec.code != "KeyA" || mods != (2|8) || spec.text != "" {
		t.Fatalf("unexpected chord result: spec=%+v mods=%d", spec, mods)
	}
	enter, mods, err := parseKeyChord("Enter")
	if err != nil || enter.vk != 13 || enter.text != "\r" || mods != 0 {
		t.Fatalf("unexpected enter result: spec=%+v mods=%d err=%v", enter, mods, err)
	}
	if _, _, err := parseKeyChord("   "); err == nil {
		t.Fatal("expected error for blank key")
	}
}

func TestExecuteActionBuiltIns(t *testing.T) {
	fake := newFakeCDPServer(t)
	defer fake.server.Close()

	var mu sync.Mutex
	var dispatched []string

	fake.cdpHandlers.Store("Runtime.evaluate", func(_ string, params map[string]any) (any, error) {
		expr, _ := params["expression"].(string)
		switch {
		case strings.Contains(expr, "__astrorderRefs = refs"):
			return map[string]any{"result": map[string]any{"value": map[string]any{
				"url":   "https://example.test",
				"title": "Demo",
				"text":  "Hello World",
				"elements": []map[string]any{
					{"ref": "e1", "tag": "button", "text": "Submit", "x": 120, "y": 80, "selector": "#submit"},
				},
				"total_elements": 1,
				"truncated":      false,
			}}}, nil
		case strings.Contains(expr, "__astrorderTarget = el"):
			return map[string]any{"result": map[string]any{"value": map[string]any{
				"tag": "input", "type": "text", "text": "", "x": 200, "y": 140, "width": 100, "height": 30,
			}}}, nil
		case strings.Contains(expr, "HTMLTextAreaElement.prototype"):
			return map[string]any{"result": map[string]any{"value": map[string]any{
				"ok": true, "tag": "input", "mode": "value",
			}}}, nil
		case strings.Contains(expr, "scrollIntoView") && strings.Contains(expr, "max_y"):
			return map[string]any{"result": map[string]any{"value": map[string]any{
				"scroll_x": 0, "scroll_y": 600, "max_y": 1800,
			}}}, nil
		case strings.Contains(expr, "matched: true"):
			return map[string]any{"result": map[string]any{"value": map[string]any{
				"matched": true, "url": "https://example.test/done", "title": "Done",
			}}}, nil
		default:
			return map[string]any{"result": map[string]any{"value": "complete"}}, nil
		}
	})
	fake.cdpHandlers.Store("Input.dispatchMouseEvent", func(_ string, params map[string]any) (any, error) {
		mu.Lock()
		dispatched = append(dispatched, "mouse:"+params["type"].(string))
		mu.Unlock()
		return map[string]any{}, nil
	})
	fake.cdpHandlers.Store("Input.dispatchKeyEvent", func(_ string, params map[string]any) (any, error) {
		mu.Lock()
		dispatched = append(dispatched, "key:"+params["type"].(string)+":"+params["key"].(string))
		mu.Unlock()
		return map[string]any{}, nil
	})
	fake.cdpHandlers.Store("Page.reload", func(_ string, _ map[string]any) (any, error) {
		mu.Lock()
		dispatched = append(dispatched, "Page.reload")
		mu.Unlock()
		return map[string]any{}, nil
	})

	m := NewSessionManager(fake.server.URL, true)
	ctx := context.Background()

	// open
	openRes, openSnap, err := m.ExecuteAction(ctx, fixtureSessionKey, "open", "", map[string]any{"url": "https://example.test"})
	if err != nil || openSnap == nil || openRes["ok"] != true {
		t.Fatalf("open failed: res=%v snap=%v err=%v", openRes, openSnap, err)
	}
	if _, hasRawShot := openRes["screenshot"]; hasRawShot {
		t.Fatalf("open should return compact metadata without base64 screenshot: %v", openRes)
	}

	// snapshot
	snapRes, _, err := m.ExecuteAction(ctx, fixtureSessionKey, "snapshot", "", map[string]any{"max_elements": 50})
	if err != nil || snapRes["title"] != "Demo" {
		t.Fatalf("snapshot failed: res=%v err=%v", snapRes, err)
	}

	// click by ref
	clickRes, clickSnap, err := m.ExecuteAction(ctx, fixtureSessionKey, "click", "", map[string]any{"ref": "e1"})
	if err != nil || clickSnap == nil || clickRes["x"] != float64(200) {
		t.Fatalf("click failed: res=%v snap=%v err=%v", clickRes, clickSnap, err)
	}

	// fill + submit
	fillRes, fillSnap, err := m.ExecuteAction(ctx, fixtureSessionKey, "fill", "", map[string]any{"label": "Query", "value": "astrorder", "submit": true})
	if err != nil || fillSnap == nil || fillRes["submitted"] != true {
		t.Fatalf("fill failed: res=%v snap=%v err=%v", fillRes, fillSnap, err)
	}

	// press
	pressRes, _, err := m.ExecuteAction(ctx, fixtureSessionKey, "press", "", map[string]any{"key": "Escape"})
	if err != nil || pressRes["key"] != "Escape" {
		t.Fatalf("press failed: res=%v err=%v", pressRes, err)
	}

	// scroll
	scrollRes, _, err := m.ExecuteAction(ctx, fixtureSessionKey, "scroll", "", map[string]any{"direction": "down", "amount": 600})
	if err != nil || scrollRes["scroll_y"] != float64(600) {
		t.Fatalf("scroll failed: res=%v err=%v", scrollRes, err)
	}

	// wait
	waitRes, _, err := m.ExecuteAction(ctx, fixtureSessionKey, "wait", "", map[string]any{"text": "Done", "timeout_ms": 1000})
	if err != nil || waitRes["matched"] != true {
		t.Fatalf("wait failed: res=%v err=%v", waitRes, err)
	}

	// tabs & reload & diagnostics
	tabsRes, _, err := m.ExecuteAction(ctx, fixtureSessionKey, "tabs", "", map[string]any{})
	if err != nil || tabsRes["action"] != "tabs" {
		t.Fatalf("tabs failed: res=%v err=%v", tabsRes, err)
	}
	if _, _, err := m.ExecuteAction(ctx, fixtureSessionKey, "reload", "", map[string]any{}); err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if diagRes, _, err := m.ExecuteAction(ctx, fixtureSessionKey, "diagnostics", "", map[string]any{}); err != nil || diagRes["action"] != "diagnostics" {
		t.Fatalf("diagnostics failed: res=%v err=%v", diagRes, err)
	}

	// unknown action fails cleanly
	if _, _, err := m.ExecuteAction(ctx, fixtureSessionKey, "bogus", "", map[string]any{}); err == nil {
		t.Fatal("expected error for unsupported action")
	}

	mu.Lock()
	joined := strings.Join(dispatched, ",")
	mu.Unlock()
	for _, want := range []string{"mouse:mousePressed", "mouse:mouseReleased", "key:keyDown:Enter", "key:keyDown:Escape", "Page.reload"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing expected CDP call %q in %q", want, joined)
		}
	}
}
