package sidecar

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"astrorder.dev/mygo/internal/bridge"
	"astrorder.dev/mygo/internal/state"
)

const (
	dbxInjectStateIdle      = ""
	dbxInjectStateInjecting = "injecting"
	dbxInjectStateInjected  = "injected"
	dbxInjectStateFailed    = "failed"
	dbxInjectStateManual    = "manual"
)

type dbxSQLInjectPayload struct {
	Filename string `json:"filename"`
	Content  string `json:"content"`
	Line     int    `json:"line,omitempty"`
	ForceNew bool   `json:"forceNew,omitempty"`
}

type dbxSQLInjectEvalResult struct {
	Ready           bool   `json:"ready"`
	OK              bool   `json:"ok"`
	TabID           string `json:"tabId"`
	Reused          bool   `json:"reused"`
	ConnectionBound bool   `json:"connectionBound"`
	Reason          string `json:"reason"`
	Error           string `json:"error"`
}

// buildDBXInjectSQLScript generates a self-contained JS expression (1:1 port of
// plugins/official/dbx-viewer/src/dbxBridge.ts) that locates DBX's Vue 3 Pinia
// "query" store and opens or updates an editable SQL query tab without ever
// auto-executing the query.
func buildDBXInjectSQLScript(payload dbxSQLInjectPayload) (string, error) {
	if strings.TrimSpace(payload.Filename) == "" {
		payload.Filename = "query.sql"
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	// Note: intentionally an expression (no trailing semicolon) so mygo.Page.EvalContext
	// evaluates it cleanly in a single round-trip and returns the JSON string result.
	script := fmt.Sprintf(`(function(){
  try {
    var payload = %s;
    function findQueryStore(doc) {
      if (!doc) return null;
      var root = doc.getElementById('root');
      var app = root && root.__vue_app__;
      var gp = app && app.config && app.config.globalProperties;
      var stores = gp && gp.$pinia && gp.$pinia._s;
      if (!stores || typeof stores.get !== 'function') return null;
      var qs = stores.get('query');
      if (!qs || typeof qs.createTab !== 'function') return null;
      return qs;
    }
    var store = findQueryStore(document);
    if (!store) {
      var frames = document.querySelectorAll('iframe');
      for (var i = 0; i < frames.length; i++) {
        try {
          store = findQueryStore(frames[i].contentDocument);
          if (store) break;
        } catch (e) {}
      }
    }
    if (!store) {
      return JSON.stringify({ ready: false, ok: false, reason: 'store_not_ready' });
    }
    if (store.isOpenTabsLoaded === false) {
      return JSON.stringify({ ready: false, ok: false, reason: 'tabs_loading' });
    }

    var tabs = Array.isArray(store.tabs) ? store.tabs : [];
    var activeTab = null;
    for (var j = 0; j < tabs.length; j++) {
      if (tabs[j] && tabs[j].id === store.activeTabId) {
        activeTab = tabs[j];
        break;
      }
    }
    var connectionId = (activeTab && activeTab.connectionId) ? activeTab.connectionId : '';
    var database = (activeTab && activeTab.database) ? activeTab.database : '';
    var schema = activeTab ? activeTab.schema : undefined;
    var catalog = activeTab ? activeTab.catalog : undefined;

    var existing = null;
    if (!payload.forceNew) {
      for (var k = 0; k < tabs.length; k++) {
        var t = tabs[k];
        if (t && t.mode === 'query' && !t.savedSqlId && !t.externalSqlPath && t.title === payload.filename) {
          existing = t;
          break;
        }
      }
    }

    window.__astrorderDbxRevealSeq = (window.__astrorderDbxRevealSeq || 0) + 1;
    if (existing && !existing.isExecuting) {
      existing.sql = payload.content;
      if (payload.line && payload.line > 0) {
        existing.editorRevealRequest = { id: window.__astrorderDbxRevealSeq, line: payload.line, column: 1 };
      }
      if (typeof store.activateTab === 'function') {
        store.activateTab(existing.id);
      } else if (typeof store.switchTab === 'function') {
        store.switchTab(existing.id);
      }
      return JSON.stringify({
        ready: true,
        ok: true,
        tabId: existing.id || '',
        reused: true,
        connectionBound: Boolean(existing.connectionId)
      });
    }

    // Never auto-execute: createTab initializes isExecuting = false and opens an
    // editable query tab so the user always confirms target DB and executes manually.
    var tabId = store.createTab(
      connectionId,
      database,
      payload.filename,
      'query',
      schema,
      payload.content,
      catalog,
      { forceNew: true }
    );
    if (tabId && store.activeTabId !== tabId) {
      if (typeof store.activateTab === 'function') {
        store.activateTab(tabId);
      } else if (typeof store.switchTab === 'function') {
        store.switchTab(tabId);
      }
    }
    if (payload.line && payload.line > 0 && Array.isArray(store.tabs)) {
      for (var m = 0; m < store.tabs.length; m++) {
        if (store.tabs[m] && store.tabs[m].id === tabId) {
          store.tabs[m].editorRevealRequest = { id: window.__astrorderDbxRevealSeq, line: payload.line, column: 1 };
          break;
        }
      }
    }
    return JSON.stringify({
      ready: true,
      ok: true,
      tabId: tabId || '',
      reused: false,
      connectionBound: Boolean(connectionId)
    });
  } catch (err) {
    return JSON.stringify({
      ready: false,
      ok: false,
      error: String(err && err.message ? err.message : err)
    });
  }
})()`, string(encoded))
	return script, nil
}

func decodeDBXInjectEvalResult(raw any) (dbxSQLInjectEvalResult, bool) {
	var out dbxSQLInjectEvalResult
	switch v := raw.(type) {
	case string:
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			return out, false
		}
		if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
			return out, false
		}
		return out, true
	case map[string]any:
		b, err := json.Marshal(v)
		if err != nil {
			return out, false
		}
		if err := json.Unmarshal(b, &out); err != nil {
			return out, false
		}
		return out, true
	default:
		return out, false
	}
}

// dispatchDBXSQLInject asynchronously waits for the embedded DBX WebView page to finish
// initializing its Vue/Pinia query store and injects sqlText into a new or matching
// editable SQL query tab (matching plugins/official/dbx-viewer/src/dbxBridge.ts 1:1).
func (p *Panel) dispatchDBXSQLInject(title, sqlText string, forceNew bool) {
	if p == nil || strings.TrimSpace(sqlText) == "" {
		return
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = "query.sql"
	}
	host := p.effectivePluginHost()
	web := host.WebHost()

	script, err := buildDBXInjectSQLScript(dbxSQLInjectPayload{
		Filename: title,
		Content:  sqlText,
		ForceNew: forceNew,
	})
	if err != nil {
		p.mu.Lock()
		p.dbxInjectStatus = dbxInjectStateFailed
		p.dbxInjectErr = err.Error()
		p.mu.Unlock()
		p.localRev().Notify()
		return
	}

	p.mu.Lock()
	p.dbxInjectGen++
	gen := p.dbxInjectGen
	p.dbxInjectStatus = dbxInjectStateInjecting
	p.dbxInjectErr = ""
	timeout := p.dbxInjectTimeout
	interval := p.dbxInjectInterval
	p.mu.Unlock()

	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	if interval <= 0 {
		interval = 150 * time.Millisecond
	}
	p.localRev().Notify()

	go func() {
		deadline := time.Now().Add(timeout)
		lastReason := ""
		for {
			p.mu.Lock()
			stale := p.dbxInjectGen != gen
			p.mu.Unlock()
			if stale {
				return
			}

			// Wait until DBX WebView is mounted and navigated to /api/v1/plugins/dbx
			// (unless a custom EvalJS test hook is active on web).
			readyToEval := false
			if web != nil {
				curURL := strings.ToLower(strings.TrimSpace(web.CurrentURL()))
				if web.Active() && (curURL == "" || strings.Contains(curURL, "/plugins/dbx")) {
					readyToEval = true
				} else if !web.Supported() {
					// Probe once in case a unit test installed SetEvalJSFn on a headless WebHost.
					readyToEval = true
				}
			}

			if readyToEval {
				evalCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				raw, evalErr := host.EvalJS(evalCtx, script)
				cancel()

				if evalErr == nil {
					if res, ok := decodeDBXInjectEvalResult(raw); ok {
						if res.Ready && res.OK {
							p.mu.Lock()
							if p.dbxInjectGen == gen {
								p.dbxInjectStatus = dbxInjectStateInjected
								p.dbxInjectErr = ""
							}
							p.mu.Unlock()
							if p.store != nil {
								msg := fmt.Sprintf("已将 %s 写入右侧 DBX（请先选择目标连接后手动执行）", title)
								if res.ConnectionBound {
									msg = fmt.Sprintf("已将 %s 写入右侧 DBX（请确认目标数据库后手动执行）", title)
								}
								p.store.PushToast(msg, state.ToastSuccess, 2800*time.Millisecond)
							}
							p.localRev().Notify()
							return
						}
						if res.Error != "" {
							lastReason = res.Error
						} else if res.Reason != "" {
							lastReason = res.Reason
						}
					}
				} else if errors.Is(evalErr, bridge.ErrWebViewUnsupported) && (web == nil || !web.Supported()) {
					// Headless / browser fallback without embedded WebView: keep banner for manual copy.
					p.mu.Lock()
					if p.dbxInjectGen == gen {
						p.dbxInjectStatus = dbxInjectStateManual
						p.dbxInjectErr = ""
					}
					p.mu.Unlock()
					p.localRev().Notify()
					return
				} else {
					lastReason = evalErr.Error()
				}
			}

			if time.Now().After(deadline) {
				reason := "DBX 页面尚未完成初始化（如开启了密码保护，请先解锁后点击「写入 DBX」重试）"
				if lastReason != "" && lastReason != "store_not_ready" && lastReason != "tabs_loading" {
					reason = "未能自动写入 DBX：" + lastReason
				}
				p.mu.Lock()
				if p.dbxInjectGen == gen {
					p.dbxInjectStatus = dbxInjectStateFailed
					p.dbxInjectErr = reason
				}
				p.mu.Unlock()
				if p.store != nil {
					p.store.PushToast(reason, state.ToastWarning, 3600*time.Millisecond)
				}
				p.localRev().Notify()
				return
			}

			time.Sleep(interval)
		}
	}()
}
