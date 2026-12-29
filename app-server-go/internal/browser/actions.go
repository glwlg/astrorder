package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const snapshotScriptTemplate = `((opts) => {
  const root = opts.selector ? document.querySelector(opts.selector) : document;
  if (!root) return { error: 'selector not found: ' + opts.selector };
  const refs = Object.create(null);
  const query = 'a[href],button,input,textarea,select,[role="button"],[role="link"],[role="tab"],[role="menuitem"],[role="checkbox"],[role="radio"],[role="switch"],[role="combobox"],[role="textbox"],[contenteditable="true"],[onclick]';
  const nodes = Array.from(root.querySelectorAll(query));
  const elements = [];
  const maxElements = opts.maxElements || 80;
  let total = 0;

  const isVisible = (el) => {
    const style = window.getComputedStyle(el);
    if (!style || style.display === 'none' || style.visibility === 'hidden' || parseFloat(style.opacity || '1') === 0) return false;
    const rect = el.getBoundingClientRect();
    return rect.width > 0 && rect.height > 0;
  };

  const labelFor = (el) => {
    const aria = (el.getAttribute('aria-label') || '').trim();
    if (aria) return aria;
    if (el.id) {
      const lbl = document.querySelector('label[for="' + CSS.escape(el.id) + '"]');
      if (lbl && lbl.innerText) return lbl.innerText.trim().slice(0, 120);
    }
    const parentLabel = el.closest('label');
    if (parentLabel && parentLabel.innerText) return parentLabel.innerText.trim().slice(0, 120);
    return (el.getAttribute('placeholder') || el.getAttribute('title') || el.getAttribute('name') || '').trim().slice(0, 120);
  };

  const hintSelector = (el) => {
    if (el.id) return '#' + CSS.escape(el.id);
    const tid = el.getAttribute('data-testid');
    if (tid) return '[data-testid="' + tid.replace(/"/g, '\\"') + '"]';
    const name = el.getAttribute('name');
    if (name) return el.tagName.toLowerCase() + '[name="' + name.replace(/"/g, '\\"') + '"]';
    return el.tagName.toLowerCase();
  };

  for (const el of nodes) {
    if (!isVisible(el)) continue;
    total++;
    if (elements.length >= maxElements) continue;
    const ref = 'e' + (elements.length + 1);
    refs[ref] = el;
    const rect = el.getBoundingClientRect();
    const tag = el.tagName.toLowerCase();
    const type = (el.getAttribute('type') || '').toLowerCase();
    const text = (el.innerText || el.textContent || '').replace(/\s+/g, ' ').trim().slice(0, 120);
    const item = {
      ref,
      tag,
      role: el.getAttribute('role') || '',
      x: Math.round(rect.left + rect.width / 2),
      y: Math.round(rect.top + rect.height / 2),
      selector: hintSelector(el),
    };
    if (type) item.type = type;
    if (text) item.text = text;
    const lbl = labelFor(el);
    if (lbl && lbl !== text) item.label = lbl;
    if (tag === 'input' || tag === 'textarea' || tag === 'select') {
      if (type === 'password') {
        item.value = el.value ? '(hidden)' : '';
      } else if (type === 'checkbox' || type === 'radio') {
        item.checked = !!el.checked;
      } else if (el.value) {
        item.value = String(el.value).slice(0, 120);
      }
    }
    if (tag === 'a' && el.getAttribute('href')) {
      item.href = el.getAttribute('href').slice(0, 200);
    }
    if (el.disabled || el.getAttribute('aria-disabled') === 'true') {
      item.disabled = true;
    }
    elements.push(item);
  }
  window.__astrorderRefs = refs;
  const textRoot = opts.selector ? root : (document.body || document.documentElement);
  const maxText = opts.maxText || 4000;
  const pageText = (textRoot && textRoot.innerText ? textRoot.innerText : '').slice(0, maxText);
  return {
    url: location.href,
    title: document.title || '',
    viewport: { width: window.innerWidth, height: window.innerHeight },
    scroll: {
      x: Math.round(window.scrollX),
      y: Math.round(window.scrollY),
      max_y: Math.max(0, Math.round((document.documentElement.scrollHeight || 0) - window.innerHeight)),
    },
    text: pageText,
    elements,
    total_elements: total,
    truncated: total > elements.length,
  };
})`

const resolveTargetScriptTemplate = `((opts) => {
  const isVisible = (el) => {
    if (!el || !el.isConnected) return false;
    const style = window.getComputedStyle(el);
    if (!style || style.display === 'none' || style.visibility === 'hidden') return false;
    const rect = el.getBoundingClientRect();
    return rect.width > 0 && rect.height > 0;
  };
  let el = null;
  if (opts.ref) {
    const refs = window.__astrorderRefs || {};
    el = refs[opts.ref] || null;
    if (!el || !el.isConnected) return { error: 'ref not found or detached (run browser snapshot again): ' + opts.ref };
  } else if (opts.selector) {
    el = document.querySelector(opts.selector);
    if (!el) return { error: 'selector not found: ' + opts.selector };
  } else if (opts.label) {
    const want = opts.label.trim().toLowerCase();
    for (const lbl of document.querySelectorAll('label')) {
      const txt = (lbl.innerText || lbl.textContent || '').replace(/\s+/g, ' ').trim().toLowerCase();
      if (txt === want || txt.includes(want)) {
        const forId = lbl.getAttribute('for');
        const target = forId ? document.getElementById(forId) : lbl.querySelector('input,textarea,select,[contenteditable="true"]');
        if (target && isVisible(target)) { el = target; break; }
      }
    }
    if (!el) {
      for (const cand of document.querySelectorAll('input,textarea,select,[contenteditable="true"]')) {
        if (!isVisible(cand)) continue;
        const fields = [cand.getAttribute('aria-label'), cand.getAttribute('placeholder'), cand.getAttribute('name'), cand.getAttribute('title')];
        if (fields.some(f => f && f.trim().toLowerCase().includes(want))) { el = cand; break; }
      }
    }
    if (!el) return { error: 'input matching label not found: ' + opts.label };
  } else if (opts.text) {
    const want = opts.text.trim().toLowerCase();
    const cands = Array.from(document.querySelectorAll('a,button,[role="button"],[role="link"],[role="tab"],[role="menuitem"],input[type="submit"],input[type="button"],label,[onclick]')).filter(isVisible);
    const norm = (n) => (n.innerText || n.textContent || n.getAttribute('aria-label') || n.value || '').replace(/\s+/g, ' ').trim().toLowerCase();
    el = cands.find(n => norm(n) === want) || cands.find(n => norm(n).includes(want)) || null;
    if (!el) return { error: 'element matching text not found: ' + opts.text };
  } else {
    return { error: 'target is required (ref, selector, text, or label)' };
  }
  el.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' });
  const rect = el.getBoundingClientRect();
  window.__astrorderTarget = el;
  return {
    tag: el.tagName.toLowerCase(),
    type: (el.getAttribute('type') || '').toLowerCase(),
    text: (el.innerText || el.textContent || '').replace(/\s+/g, ' ').trim().slice(0, 120),
    x: Math.round(rect.left + rect.width / 2),
    y: Math.round(rect.top + rect.height / 2),
    width: Math.round(rect.width),
    height: Math.round(rect.height),
    contentEditable: !!el.isContentEditable,
  };
})`

const fillTargetScriptTemplate = `((opts) => {
  const el = window.__astrorderTarget;
  if (!el || !el.isConnected) return { error: 'resolved element is no longer attached' };
  el.focus();
  const tag = el.tagName.toLowerCase();
  if (tag === 'select') {
    const want = opts.value;
    const match = Array.from(el.options).find(o => o.value === want || (o.textContent || '').trim() === want);
    if (!match) return { error: 'select option not found: ' + want };
    el.value = match.value;
    el.dispatchEvent(new Event('input', { bubbles: true }));
    el.dispatchEvent(new Event('change', { bubbles: true }));
    return { ok: true, tag, mode: 'select' };
  }
  if (el.isContentEditable) {
    if (opts.clear) {
      el.textContent = '';
    }
    return { ok: true, tag, mode: 'contenteditable' };
  }
  const proto = tag === 'textarea' ? window.HTMLTextAreaElement.prototype : window.HTMLInputElement.prototype;
  const desc = Object.getOwnPropertyDescriptor(proto, 'value');
  const nextVal = opts.clear ? opts.value : (String(el.value || '') + opts.value);
  if (desc && typeof desc.set === 'function') {
    desc.set.call(el, nextVal);
  } else {
    el.value = nextVal;
  }
  el.dispatchEvent(new Event('input', { bubbles: true }));
  el.dispatchEvent(new Event('change', { bubbles: true }));
  return { ok: true, tag, mode: 'value' };
})`

type keySpec struct {
	key  string
	code string
	vk   int
	text string
}

var namedKeys = map[string]keySpec{
	"enter":      {key: "Enter", code: "Enter", vk: 13, text: "\r"},
	"return":     {key: "Enter", code: "Enter", vk: 13, text: "\r"},
	"tab":        {key: "Tab", code: "Tab", vk: 9},
	"escape":     {key: "Escape", code: "Escape", vk: 27},
	"esc":        {key: "Escape", code: "Escape", vk: 27},
	"backspace":  {key: "Backspace", code: "Backspace", vk: 8},
	"delete":     {key: "Delete", code: "Delete", vk: 46},
	"space":      {key: " ", code: "Space", vk: 32, text: " "},
	"arrowup":    {key: "ArrowUp", code: "ArrowUp", vk: 38},
	"arrowdown":  {key: "ArrowDown", code: "ArrowDown", vk: 40},
	"arrowleft":  {key: "ArrowLeft", code: "ArrowLeft", vk: 37},
	"arrowright": {key: "ArrowRight", code: "ArrowRight", vk: 39},
	"home":       {key: "Home", code: "Home", vk: 36},
	"end":        {key: "End", code: "End", vk: 35},
	"pageup":     {key: "PageUp", code: "PageUp", vk: 33},
	"pagedown":   {key: "PageDown", code: "PageDown", vk: 34},
}

func parseKeyChord(chord string) (keySpec, int, error) {
	raw := strings.TrimSpace(chord)
	if raw == "" {
		return keySpec{}, 0, errors.New("key is required")
	}
	parts := strings.Split(raw, "+")
	modifiers := 0
	keyToken := ""
	for i, part := range parts {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		if i < len(parts)-1 {
			switch strings.ToLower(p) {
			case "alt", "option":
				modifiers |= 1
				continue
			case "ctrl", "control":
				modifiers |= 2
				continue
			case "meta", "cmd", "command", "super":
				modifiers |= 4
				continue
			case "shift":
				modifiers |= 8
				continue
			}
		}
		keyToken = p
	}
	if keyToken == "" {
		return keySpec{}, 0, fmt.Errorf("invalid key: %q", chord)
	}
	if spec, ok := namedKeys[strings.ToLower(keyToken)]; ok {
		return spec, modifiers, nil
	}
	runes := []rune(keyToken)
	if len(runes) == 1 {
		ch := runes[0]
		upper := strings.ToUpper(string(ch))
		code := ""
		vk := int(ch)
		if ch >= 'a' && ch <= 'z' {
			code = "Key" + upper
			vk = int(upper[0])
		} else if ch >= 'A' && ch <= 'Z' {
			code = "Key" + upper
			vk = int(ch)
		} else if ch >= '0' && ch <= '9' {
			code = "Digit" + string(ch)
		}
		text := string(ch)
		if modifiers&(1|2|4) != 0 {
			text = ""
		}
		return keySpec{key: string(ch), code: code, vk: vk, text: text}, modifiers, nil
	}
	return keySpec{key: keyToken, code: keyToken}, modifiers, nil
}

func (h *Handler) invokeAction(ctx context.Context, input map[string]any) (any, error) {
	action, _ := input["action"].(string)
	action = strings.ToLower(strings.TrimSpace(action))
	if action == "" {
		return nil, errors.New("action is required")
	}
	sessionKey, err := h.resolveSessionKey(ctx, input)
	if err != nil {
		return nil, err
	}
	targetID, _ := input["target_id"].(string)
	targetID = strings.TrimSpace(targetID)

	res, snap, err := h.manager.ExecuteAction(ctx, sessionKey, action, targetID, input)
	if err != nil {
		return nil, err
	}
	if snap != nil {
		parts := strings.SplitN(sessionKey, "::", 2)
		if len(parts) == 2 {
			h.publishMirrorUpdated(ctx, parts[0], parts[1], snap)
		}
	}
	return res, nil
}

func evalJSValue(ctx context.Context, client *CDPClient, expr string, out any) error {
	raw, err := client.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"awaitPromise":  true,
		"returnByValue": true,
	})
	if err != nil {
		return err
	}
	var env struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception *struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return err
	}
	if env.ExceptionDetails != nil {
		msg := env.ExceptionDetails.Text
		if env.ExceptionDetails.Exception != nil && env.ExceptionDetails.Exception.Description != "" {
			msg = env.ExceptionDetails.Exception.Description
		}
		return errors.New(msg)
	}
	if out == nil || len(env.Result.Value) == 0 {
		return nil
	}
	return json.Unmarshal(env.Result.Value, out)
}

func dispatchKeyChord(ctx context.Context, client *CDPClient, chord string) error {
	spec, modifiers, err := parseKeyChord(chord)
	if err != nil {
		return err
	}
	down := map[string]any{
		"type":      "keyDown",
		"key":       spec.key,
		"modifiers": modifiers,
	}
	if spec.code != "" {
		down["code"] = spec.code
	}
	if spec.vk != 0 {
		down["windowsVirtualKeyCode"] = spec.vk
		down["nativeVirtualKeyCode"] = spec.vk
	}
	if spec.text != "" {
		down["text"] = spec.text
		down["unmodifiedText"] = spec.text
	}
	if _, err := client.Call(ctx, "Input.dispatchKeyEvent", down); err != nil {
		return err
	}
	up := map[string]any{
		"type":      "keyUp",
		"key":       spec.key,
		"modifiers": modifiers,
	}
	if spec.code != "" {
		up["code"] = spec.code
	}
	if spec.vk != 0 {
		up["windowsVirtualKeyCode"] = spec.vk
		up["nativeVirtualKeyCode"] = spec.vk
	}
	_, err = client.Call(ctx, "Input.dispatchKeyEvent", up)
	return err
}

func compactSnapshotMeta(action string, snap *Snapshot) map[string]any {
	out := map[string]any{
		"ok":     true,
		"action": action,
	}
	if snap != nil {
		out["url"] = snap.URL
		out["title"] = snap.Title
		out["target_id"] = snap.TargetID
		out["active_target_id"] = snap.ActiveTargetID
		out["tabs"] = snap.Tabs
		out["error_count"] = snap.ErrorCount
		out["session_key"] = snap.SessionKey
		if snap.Adopted {
			out["adopted"] = true
		}
		if snap.SkippedNavigation {
			out["skipped_navigation"] = true
		}
	}
	return out
}

func intParam(input map[string]any, key string, def, minVal, maxVal int) int {
	val := def
	switch v := input[key].(type) {
	case int:
		val = v
	case float64:
		val = int(v)
	case json.Number:
		if n, err := v.Int64(); err == nil {
			val = int(n)
		}
	}
	if val < minVal {
		val = minVal
	}
	if maxVal > 0 && val > maxVal {
		val = maxVal
	}
	return val
}

func floatParamPtr(input map[string]any, key string) *float64 {
	switch v := input[key].(type) {
	case float64:
		f := v
		return &f
	case int:
		f := float64(v)
		return &f
	case json.Number:
		if f, err := v.Float64(); err == nil {
			return &f
		}
	}
	return nil
}

// ExecuteAction runs a built-in structured browser action on this session's tab.
func (m *SessionManager) ExecuteAction(ctx context.Context, sessionKey, action, targetID string, input map[string]any) (map[string]any, *Snapshot, error) {
	switch action {
	case "open":
		rawURL, _ := input["url"].(string)
		rawURL = strings.TrimSpace(rawURL)
		if rawURL == "" {
			return nil, nil, errors.New("url is required")
		}
		var snap *Snapshot
		var err error
		if newTab, _ := input["new_tab"].(bool); newTab {
			snap, err = m.NewTab(ctx, sessionKey, rawURL)
		} else {
			noAdopt, _ := input["no_adopt"].(bool)
			snap, err = m.NavigateWithOptions(ctx, sessionKey, rawURL, targetID, NavigateOptions{
				AllowAdopt: targetID == "" && !noAdopt,
			})
		}
		if err != nil {
			return nil, nil, err
		}
		return compactSnapshotMeta("open", snap), snap, nil

	case "tabs":
		if err := m.EnsureBrowser(ctx); err != nil {
			return nil, nil, err
		}
		tabs, err := m.ListTabs(ctx, sessionKey)
		if err != nil {
			return nil, nil, err
		}
		unowned, _ := m.ListUnownedTabs(ctx)
		if unowned == nil {
			unowned = []Tab{}
		}
		ownedTabs := tabs.Tabs
		if ownedTabs == nil {
			ownedTabs = []Tab{}
		}
		return map[string]any{
			"ok":               true,
			"action":           "tabs",
			"session_key":      tabs.SessionKey,
			"active_target_id": tabs.ActiveTargetID,
			"tabs":             ownedTabs,
			"unowned_tabs":     unowned,
		}, nil, nil

	case "adopt_tab":
		var snap *Snapshot
		var err error
		if targetID != "" {
			snap, err = m.AdoptTab(ctx, sessionKey, targetID)
		} else if rawURL, _ := input["url"].(string); strings.TrimSpace(rawURL) != "" {
			snap, err = m.AdoptMatchingTab(ctx, sessionKey, rawURL)
		} else {
			return nil, nil, errors.New("adopt_tab requires target_id or url")
		}
		if err != nil {
			return nil, nil, err
		}
		return compactSnapshotMeta("adopt_tab", snap), snap, nil

	case "detach_tab":
		if targetID == "" {
			return nil, nil, errors.New("target_id is required")
		}
		snap, err := m.DetachTab(ctx, sessionKey, targetID)
		if err != nil {
			return nil, nil, err
		}
		return compactSnapshotMeta("detach_tab", snap), snap, nil

	case "new_tab":
		rawURL, _ := input["url"].(string)
		snap, err := m.NewTab(ctx, sessionKey, strings.TrimSpace(rawURL))
		if err != nil {
			return nil, nil, err
		}
		return compactSnapshotMeta("new_tab", snap), snap, nil

	case "select_tab":
		if targetID == "" {
			return nil, nil, errors.New("target_id is required")
		}
		snap, err := m.SelectTab(ctx, sessionKey, targetID)
		if err != nil {
			return nil, nil, err
		}
		return compactSnapshotMeta("select_tab", snap), snap, nil

	case "close_tab":
		if targetID == "" {
			return nil, nil, errors.New("target_id is required")
		}
		snap, err := m.CloseTab(ctx, sessionKey, targetID)
		if err != nil {
			return nil, nil, err
		}
		return compactSnapshotMeta("close_tab", snap), snap, nil

	case "diagnostics":
		diag, err := m.Diagnostics(ctx, sessionKey, targetID)
		if err != nil {
			return nil, nil, err
		}
		return map[string]any{
			"ok":          true,
			"action":      "diagnostics",
			"session_key": diag.SessionKey,
			"target_id":   diag.TargetID,
			"logs":        diag.Logs,
		}, nil, nil

	case "back", "forward":
		snap, err := m.Interact(ctx, sessionKey, action, targetID, nil, nil, nil, nil, nil, nil)
		if err != nil {
			return nil, nil, err
		}
		return compactSnapshotMeta(action, snap), snap, nil

	case "reload":
		page, _, err := m.SessionPage(ctx, sessionKey, false, true, targetID)
		if err != nil {
			return nil, nil, err
		}
		client, err := m.ConnectPage(ctx, page, sessionKey)
		if err != nil {
			return nil, nil, err
		}
		_, err = client.Call(ctx, "Page.reload", map[string]any{})
		_ = client.CloseNow()
		if err != nil {
			return nil, nil, err
		}
		time.Sleep(400 * time.Millisecond)
		snap, err := m.CaptureScreenshot(ctx, sessionKey, false, page.ID)
		if err != nil {
			return nil, nil, err
		}
		return compactSnapshotMeta("reload", snap), snap, nil

	case "snapshot":
		page, _, err := m.SessionPage(ctx, sessionKey, false, true, targetID)
		if err != nil {
			return nil, nil, err
		}
		client, err := m.ConnectPage(ctx, page, sessionKey)
		if err != nil {
			return nil, nil, err
		}
		defer client.CloseNow()

		sel, _ := input["selector"].(string)
		optsJSON, _ := json.Marshal(map[string]any{
			"selector":    strings.TrimSpace(sel),
			"maxElements": intParam(input, "max_elements", 80, 1, 200),
			"maxText":     intParam(input, "max_text", 4000, 200, 20000),
		})
		var res map[string]any
		if err := evalJSValue(ctx, client, snapshotScriptTemplate+"("+string(optsJSON)+")", &res); err != nil {
			return nil, nil, err
		}
		if errMsg, _ := res["error"].(string); errMsg != "" {
			return nil, nil, errors.New(errMsg)
		}
		rawURL, _ := res["url"].(string)
		rawTitle, _ := res["title"].(string)
		cfg := m.GetRedactionConfig(ctx)
		if cfg.Enabled {
			summary := RedactSnapshotPayload(m.redactor, sessionKey, res, cfg, m.collectVaultSecrets())
			m.recordAndPublishRedaction(ctx, sessionKey, "browser.snapshot", "snapshot", rawURL, rawTitle, summary)
		}
		res["ok"] = true
		res["action"] = "snapshot"
		res["session_key"] = sessionKey
		res["target_id"] = page.ID
		return res, nil, nil

	case "click":
		page, _, err := m.SessionPage(ctx, sessionKey, false, true, targetID)
		if err != nil {
			return nil, nil, err
		}
		client, err := m.ConnectPage(ctx, page, sessionKey)
		if err != nil {
			return nil, nil, err
		}
		ref, _ := input["ref"].(string)
		sel, _ := input["selector"].(string)
		txt, _ := input["text"].(string)
		xPtr, yPtr := floatParamPtr(input, "x"), floatParamPtr(input, "y")
		btn, _ := input["button"].(string)
		if btn == "" {
			btn = "left"
		}
		if btn != "left" && btn != "right" && btn != "middle" {
			_ = client.CloseNow()
			return nil, nil, fmt.Errorf("invalid button: %s", btn)
		}
		clickCount := 1
		if dbl, _ := input["double"].(bool); dbl {
			clickCount = 2
		}
		var cx, cy float64
		var matched map[string]any
		if strings.TrimSpace(ref) != "" || strings.TrimSpace(sel) != "" || strings.TrimSpace(txt) != "" {
			optsJSON, _ := json.Marshal(map[string]any{
				"ref":      strings.TrimSpace(ref),
				"selector": strings.TrimSpace(sel),
				"text":     strings.TrimSpace(txt),
			})
			var info map[string]any
			if err := evalJSValue(ctx, client, resolveTargetScriptTemplate+"("+string(optsJSON)+")", &info); err != nil {
				_ = client.CloseNow()
				return nil, nil, err
			}
			if errMsg, _ := info["error"].(string); errMsg != "" {
				_ = client.CloseNow()
				return nil, nil, errors.New(errMsg)
			}
			cx, _ = info["x"].(float64)
			cy, _ = info["y"].(float64)
			matched = info
		} else if xPtr != nil && yPtr != nil {
			cx, cy = *xPtr, *yPtr
		} else {
			_ = client.CloseNow()
			return nil, nil, errors.New("click requires ref, selector, text, or x/y coordinates")
		}
		_, _ = client.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": cx, "y": cy})
		_, _ = client.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mousePressed", "x": cx, "y": cy, "button": btn, "clickCount": clickCount})
		_, err = client.Call(ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseReleased", "x": cx, "y": cy, "button": btn, "clickCount": clickCount})
		_ = client.CloseNow()
		if err != nil {
			return nil, nil, err
		}
		time.Sleep(250 * time.Millisecond)
		snap, err := m.CaptureScreenshot(ctx, sessionKey, false, page.ID)
		if err != nil {
			return nil, nil, err
		}
		out := compactSnapshotMeta("click", snap)
		out["x"], out["y"] = cx, cy
		if matched != nil {
			out["matched"] = matched
		}
		return out, snap, nil

	case "fill":
		val, hasVal := input["value"].(string)
		if !hasVal {
			return nil, nil, errors.New("value is required")
		}
		clearFirst := true
		if rawClear, exists := input["clear"]; exists {
			if b, ok := rawClear.(bool); ok {
				clearFirst = b
			}
		}
		page, _, err := m.SessionPage(ctx, sessionKey, false, true, targetID)
		if err != nil {
			return nil, nil, err
		}
		client, err := m.ConnectPage(ctx, page, sessionKey)
		if err != nil {
			return nil, nil, err
		}
		ref, _ := input["ref"].(string)
		sel, _ := input["selector"].(string)
		lbl, _ := input["label"].(string)
		optsJSON, _ := json.Marshal(map[string]any{
			"ref":      strings.TrimSpace(ref),
			"selector": strings.TrimSpace(sel),
			"label":    strings.TrimSpace(lbl),
		})
		var info map[string]any
		if err := evalJSValue(ctx, client, resolveTargetScriptTemplate+"("+string(optsJSON)+")", &info); err != nil {
			_ = client.CloseNow()
			return nil, nil, err
		}
		if errMsg, _ := info["error"].(string); errMsg != "" {
			_ = client.CloseNow()
			return nil, nil, errors.New(errMsg)
		}
		fillJSON, _ := json.Marshal(map[string]any{"value": val, "clear": clearFirst})
		var fillRes map[string]any
		if err := evalJSValue(ctx, client, fillTargetScriptTemplate+"("+string(fillJSON)+")", &fillRes); err != nil {
			_ = client.CloseNow()
			return nil, nil, err
		}
		if errMsg, _ := fillRes["error"].(string); errMsg != "" {
			_ = client.CloseNow()
			return nil, nil, errors.New(errMsg)
		}
		if mode, _ := fillRes["mode"].(string); mode == "contenteditable" && val != "" {
			if _, err := client.Call(ctx, "Input.insertText", map[string]any{"text": val}); err != nil {
				_ = client.CloseNow()
				return nil, nil, err
			}
		}
		submitted := false
		if sub, _ := input["submit"].(bool); sub {
			if err := dispatchKeyChord(ctx, client, "Enter"); err != nil {
				_ = client.CloseNow()
				return nil, nil, err
			}
			submitted = true
			time.Sleep(250 * time.Millisecond)
		}
		_ = client.CloseNow()
		snap, err := m.CaptureScreenshot(ctx, sessionKey, false, page.ID)
		if err != nil {
			return nil, nil, err
		}
		out := compactSnapshotMeta("fill", snap)
		out["matched"] = info
		out["submitted"] = submitted
		return out, snap, nil

	case "press":
		keyStr, _ := input["key"].(string)
		page, _, err := m.SessionPage(ctx, sessionKey, false, true, targetID)
		if err != nil {
			return nil, nil, err
		}
		client, err := m.ConnectPage(ctx, page, sessionKey)
		if err != nil {
			return nil, nil, err
		}
		err = dispatchKeyChord(ctx, client, keyStr)
		_ = client.CloseNow()
		if err != nil {
			return nil, nil, err
		}
		time.Sleep(150 * time.Millisecond)
		snap, err := m.CaptureScreenshot(ctx, sessionKey, false, page.ID)
		if err != nil {
			return nil, nil, err
		}
		out := compactSnapshotMeta("press", snap)
		out["key"] = keyStr
		return out, snap, nil

	case "scroll":
		page, _, err := m.SessionPage(ctx, sessionKey, false, true, targetID)
		if err != nil {
			return nil, nil, err
		}
		client, err := m.ConnectPage(ctx, page, sessionKey)
		if err != nil {
			return nil, nil, err
		}
		dir, _ := input["direction"].(string)
		dir = strings.ToLower(strings.TrimSpace(dir))
		sel, _ := input["selector"].(string)
		sel = strings.TrimSpace(sel)
		amount := intParam(input, "amount", 600, 1, 20000)
		if dir == "" && sel == "" {
			dir = "down"
		}
		scrollJSON, _ := json.Marshal(map[string]any{"direction": dir, "amount": amount, "selector": sel})
		scrollExpr := `((o) => {
			const el = o.selector ? document.querySelector(o.selector) : null;
			if (o.selector && !el) return { error: 'selector not found: ' + o.selector };
			if (el && !o.direction) {
				el.scrollIntoView({ block: 'center', inline: 'center', behavior: 'instant' });
			} else {
				const target = el || window;
				const docH = el ? el.scrollHeight : (document.documentElement.scrollHeight || document.body.scrollHeight || 0);
				if (o.direction === 'top') target.scrollTo(0, 0);
				else if (o.direction === 'bottom') target.scrollTo(0, docH);
				else if (o.direction === 'up') target.scrollBy(0, -o.amount);
				else target.scrollBy(0, o.amount);
			}
			return {
				scroll_x: Math.round(window.scrollX),
				scroll_y: Math.round(window.scrollY),
				max_y: Math.max(0, Math.round((document.documentElement.scrollHeight || 0) - window.innerHeight)),
			};
		})(` + string(scrollJSON) + `)`
		var scrollRes map[string]any
		err = evalJSValue(ctx, client, scrollExpr, &scrollRes)
		_ = client.CloseNow()
		if err != nil {
			return nil, nil, err
		}
		if errMsg, _ := scrollRes["error"].(string); errMsg != "" {
			return nil, nil, errors.New(errMsg)
		}
		time.Sleep(150 * time.Millisecond)
		snap, err := m.CaptureScreenshot(ctx, sessionKey, false, page.ID)
		if err != nil {
			return nil, nil, err
		}
		out := compactSnapshotMeta("scroll", snap)
		for k, v := range scrollRes {
			out[k] = v
		}
		return out, snap, nil

	case "wait":
		sel, _ := input["selector"].(string)
		txt, _ := input["text"].(string)
		urlSub, _ := input["url"].(string)
		sel, txt, urlSub = strings.TrimSpace(sel), strings.TrimSpace(txt), strings.TrimSpace(urlSub)
		ms := intParam(input, "ms", 0, 0, 30000)
		timeoutMS := intParam(input, "timeout_ms", 10000, 100, 30000)

		if sel == "" && txt == "" && urlSub == "" {
			if ms <= 0 {
				return nil, nil, errors.New("wait requires selector, text, url, or ms")
			}
			select {
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			case <-time.After(time.Duration(ms) * time.Millisecond):
				return map[string]any{"ok": true, "action": "wait", "waited_ms": ms, "session_key": sessionKey}, nil, nil
			}
		}

		page, _, err := m.SessionPage(ctx, sessionKey, false, true, targetID)
		if err != nil {
			return nil, nil, err
		}
		client, err := m.ConnectPage(ctx, page, sessionKey)
		if err != nil {
			return nil, nil, err
		}
		defer client.CloseNow()

		condJSON, _ := json.Marshal(map[string]any{"selector": sel, "text": txt, "url": urlSub})
		checkExpr := `((c) => {
			if (c.url && !location.href.includes(c.url)) return { matched: false, url: location.href, title: document.title || '' };
			if (c.selector) {
				const el = document.querySelector(c.selector);
				if (!el) return { matched: false, url: location.href, title: document.title || '' };
				const st = window.getComputedStyle(el);
				const r = el.getBoundingClientRect();
				if (!st || st.display === 'none' || st.visibility === 'hidden' || (r.width === 0 && r.height === 0)) {
					return { matched: false, url: location.href, title: document.title || '' };
				}
			}
			if (c.text && !(document.body && document.body.innerText && document.body.innerText.includes(c.text))) {
				return { matched: false, url: location.href, title: document.title || '' };
			}
			return { matched: true, url: location.href, title: document.title || '' };
		})(` + string(condJSON) + `)`

		start := time.Now()
		deadline := start.Add(time.Duration(timeoutMS) * time.Millisecond)
		for {
			var state struct {
				Matched bool   `json:"matched"`
				URL     string `json:"url"`
				Title   string `json:"title"`
			}
			if err := evalJSValue(ctx, client, checkExpr, &state); err == nil && state.Matched {
				return map[string]any{
					"ok":          true,
					"action":      "wait",
					"matched":     true,
					"elapsed_ms":  time.Since(start).Milliseconds(),
					"url":         state.URL,
					"title":       state.Title,
					"target_id":   page.ID,
					"session_key": sessionKey,
				}, nil, nil
			}
			if !time.Now().Before(deadline) {
				return nil, nil, fmt.Errorf("wait timed out after %dms", timeoutMS)
			}
			select {
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			case <-time.After(150 * time.Millisecond):
			}
		}

	default:
		return nil, nil, fmt.Errorf("unsupported browser action: %s", action)
	}
}
