package browser

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// NavigateOptions controls how NavigateWithOptions selects and navigates a tab.
type NavigateOptions struct {
	AllowAdopt bool
}

// isAdoptableURL returns true for normal web pages (http/https) that can safely
// be adopted into an Astrorder session. Internal browser pages and blank tabs
// are excluded.
func isAdoptableURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "http" || scheme == "https") && u.Host != ""
}

func isAdoptablePage(p PageTarget) bool {
	if p.ID == "" || p.WebSocketDebuggerURL == "" {
		return false
	}
	if p.Type != "" && p.Type != "page" {
		return false
	}
	return isAdoptableURL(p.URL)
}

func canonicalOrigin(u *url.URL) string {
	if u == nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	if scheme == "" || host == "" {
		return ""
	}
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return scheme + "://" + host
}

func normalizeURLPath(p string) string {
	return strings.TrimRight(p, "/")
}

// matchURLScore compares an open tab's URL against a desired target URL.
// Returns:
//
//	3 = exact match (same origin, normalized path, query, and requested fragment)
//	2 = same origin and target path prefix match
//	1 = same origin
//	0 = different origin or invalid URL
func matchURLScore(pageURL, wantURL string) int {
	cur, err1 := url.Parse(strings.TrimSpace(pageURL))
	want, err2 := url.Parse(strings.TrimSpace(wantURL))
	if err1 != nil || err2 != nil {
		return 0
	}
	if canonicalOrigin(cur) == "" || canonicalOrigin(cur) != canonicalOrigin(want) {
		return 0
	}
	curPath := normalizeURLPath(cur.Path)
	wantPath := normalizeURLPath(want.Path)
	if curPath == wantPath && cur.RawQuery == want.RawQuery && (want.Fragment == "" || cur.Fragment == want.Fragment) {
		return 3
	}
	if wantPath != "" && (curPath == wantPath || strings.HasPrefix(curPath, wantPath+"/")) {
		return 2
	}
	return 1
}

// shouldSkipNavigation returns true when an adopted tab is already on the
// requested page (or on a post-login page under the requested origin root), so
// we avoid reloading the page and losing per-tab sessionStorage / in-memory SPA
// authentication state.
func shouldSkipNavigation(currentURL, wantURL string) bool {
	cur, err1 := url.Parse(strings.TrimSpace(currentURL))
	want, err2 := url.Parse(strings.TrimSpace(wantURL))
	if err1 != nil || err2 != nil {
		return false
	}
	if canonicalOrigin(cur) == "" || canonicalOrigin(cur) != canonicalOrigin(want) {
		return false
	}
	curPath := normalizeURLPath(cur.Path)
	wantPath := normalizeURLPath(want.Path)
	// Exact match (ignoring trailing slash; if caller didn't specify a hash
	// fragment, keep any active SPA hash route on the same document).
	if curPath == wantPath && cur.RawQuery == want.RawQuery && (want.Fragment == "" || cur.Fragment == want.Fragment) {
		return true
	}
	// Caller requested the bare origin root (e.g. https://oa.corp.com or /)
	// while the user's adopted tab is already logged in on a deeper path.
	if wantPath == "" && want.RawQuery == "" && want.Fragment == "" {
		return true
	}
	return false
}

func (m *SessionManager) activateTargetBestEffort(ctx context.Context, targetID string) {
	ver, err := m.endpoints.GetVersion(ctx)
	if err != nil || ver.WebSocketDebuggerURL == "" {
		return
	}
	client, err := DialCDP(ctx, ver.WebSocketDebuggerURL)
	if err != nil {
		return
	}
	defer client.CloseNow()
	_, _ = client.Call(ctx, "Target.activateTarget", map[string]any{"targetId": targetID})
}

func (m *SessionManager) untagPageBestEffort(ctx context.Context, page *PageTarget) {
	if page == nil || page.WebSocketDebuggerURL == "" {
		return
	}
	untagCtx, cancel := context.WithTimeout(ctx, recoveryProbeTimeout)
	defer cancel()
	client, err := DialCDP(untagCtx, page.WebSocketDebuggerURL)
	if err != nil {
		return
	}
	defer client.CloseNow()
	_, _ = client.Call(untagCtx, "Runtime.evaluate", map[string]any{
		"expression":    `if (typeof window.name === 'string' && window.name.startsWith('astrorder:')) { window.name = ''; window.dispatchEvent(new Event('astrorder:session-unbound')); }`,
		"returnByValue": true,
	})
}

// claimUnownedPage verifies via live CDP probe that page is not owned by any
// other Astrorder session, tags it with sessionKey, activates it, and persists
// ownership. Must be called while the session's page lock is held.
func (m *SessionManager) claimUnownedPage(ctx context.Context, sessionKey string, page PageTarget) (*PageTarget, error) {
	if !isAdoptablePage(page) {
		return nil, errors.New("仅支持接管普通网页标签页（http/https）")
	}

	m.targetMu.Lock()
	for owner, targets := range m.sessionTargets {
		if ownsTarget(targets, page.ID) {
			if owner == sessionKey {
				activeChanged := m.sessionActive[sessionKey] != page.ID
				m.sessionActive[sessionKey] = page.ID
				m.targetMu.Unlock()
				if activeChanged {
					m.persistTargets()
				}
				m.activateTargetBestEffort(ctx, page.ID)
				cp := page
				return &cp, nil
			}
			m.targetMu.Unlock()
			return nil, errors.New("该标签页已属于其他会话")
		}
	}
	if other := m.adopting[page.ID]; other != "" && other != sessionKey {
		m.targetMu.Unlock()
		return nil, errors.New("该标签页正在被其他会话接管")
	}
	m.adopting[page.ID] = sessionKey
	m.targetMu.Unlock()

	defer func() {
		m.targetMu.Lock()
		if m.adopting[page.ID] == sessionKey {
			delete(m.adopting, page.ID)
		}
		m.targetMu.Unlock()
	}()

	// Verify live window.name outside targetMu so we never steal a tab whose
	// ownership hasn't been recovered into memory yet.
	probeCtx, cancel := context.WithTimeout(ctx, recoveryProbeTimeout)
	ownerKey, err := probeSessionMarker(probeCtx, page)
	cancel()
	if err != nil {
		return nil, fmt.Errorf("检查标签页归属失败: %w", err)
	}
	if ownerKey != "" && ownerKey != sessionKey {
		return nil, errors.New("该标签页已属于其他会话")
	}

	if err := m.tagPage(ctx, &page, sessionKey); err != nil {
		return nil, fmt.Errorf("绑定浏览器标签页失败: %w", err)
	}
	m.activateTargetBestEffort(ctx, page.ID)

	m.targetMu.Lock()
	for owner, targets := range m.sessionTargets {
		if owner != sessionKey && ownsTarget(targets, page.ID) {
			m.targetMu.Unlock()
			return nil, errors.New("该标签页已属于其他会话")
		}
	}
	if !ownsTarget(m.sessionTargets[sessionKey], page.ID) {
		m.sessionTargets[sessionKey] = append(m.sessionTargets[sessionKey], page.ID)
	}
	m.sessionActive[sessionKey] = page.ID
	m.adoptedTargets[page.ID] = true
	delete(m.adopting, page.ID)
	m.targetMu.Unlock()

	m.persistTargets()
	cp := page
	return &cp, nil
}

// ListUnownedTabs discovers currently open web tabs (http/https) in the managed
// browser that are not owned by any Astrorder session. It never launches a
// browser process.
func (m *SessionManager) ListUnownedTabs(ctx context.Context) ([]Tab, error) {
	pages, err := m.endpoints.ListPages(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取浏览器标签页失败: %w", err)
	}

	m.targetMu.Lock()
	known := make(map[string]bool)
	for _, targets := range m.sessionTargets {
		for _, id := range targets {
			known[id] = true
		}
	}
	for id := range m.adopting {
		known[id] = true
	}
	m.targetMu.Unlock()

	var candidates []PageTarget
	for _, p := range pages {
		if known[p.ID] || !isAdoptablePage(p) {
			continue
		}
		candidates = append(candidates, p)
	}
	if len(candidates) == 0 {
		return []Tab{}, nil
	}

	scanCtx, cancel := context.WithTimeout(ctx, recoveryTimeout)
	defer cancel()

	type probeResult struct {
		page  PageTarget
		owner string
		err   error
	}
	jobs := make(chan PageTarget, len(candidates))
	results := make(chan probeResult, len(candidates))
	for _, p := range candidates {
		jobs <- p
	}
	close(jobs)

	var wg sync.WaitGroup
	workers := min(recoveryWorkers, len(candidates))
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for page := range jobs {
				pCtx, stop := context.WithTimeout(scanCtx, recoveryProbeTimeout)
				owner, pErr := probeSessionMarker(pCtx, page)
				stop()
				results <- probeResult{page: page, owner: owner, err: pErr}
			}
		}()
	}
	wg.Wait()
	close(results)
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	unownedSet := make(map[string]bool, len(candidates))
	for res := range results {
		// Fail closed: skip any tab that errored or already carries an Astrorder marker.
		if res.err == nil && res.owner == "" {
			unownedSet[res.page.ID] = true
		}
	}

	// Re-check ownership map after concurrent probes so recently claimed tabs aren't listed.
	m.targetMu.Lock()
	for _, targets := range m.sessionTargets {
		for _, id := range targets {
			delete(unownedSet, id)
		}
	}
	for id := range m.adopting {
		delete(unownedSet, id)
	}
	m.targetMu.Unlock()

	tabs := make([]Tab, 0, len(unownedSet))
	for _, p := range candidates {
		if !unownedSet[p.ID] {
			continue
		}
		title := strings.TrimSpace(p.Title)
		if title == "" {
			title = "无标题标签页"
		}
		tabs = append(tabs, Tab{
			ID:     p.ID,
			Title:  title,
			URL:    p.URL,
			Active: false,
		})
	}
	return tabs, nil
}

// AdoptTab claims an existing unowned browser tab into sessionKey without
// reloading the page, preserving per-tab sessionStorage and SPA login state.
func (m *SessionManager) AdoptTab(ctx context.Context, sessionKey, targetID string) (*Snapshot, error) {
	targetID = strings.TrimSpace(targetID)
	if targetID == "" {
		return nil, errors.New("target_id is required")
	}
	if err := m.EnsureBrowser(ctx); err != nil {
		return nil, err
	}

	releaseSession, err := m.acquireLock(ctx, sessionKey, false)
	if err != nil {
		return nil, err
	}
	defer releaseSession()

	var alreadyOwned bool
	if err := func() error {
		releasePage, err := m.acquireLock(ctx, sessionKey, true)
		if err != nil {
			return err
		}
		defer releasePage()

		pages, err := m.sessionPages(ctx, sessionKey, "")
		if err != nil {
			return err
		}

		var target *PageTarget
		for i := range pages {
			if pages[i].ID == targetID {
				p := pages[i]
				target = &p
				break
			}
		}
		if target == nil {
			return errors.New("指定的浏览器标签页不存在或已关闭")
		}

		m.targetMu.Lock()
		alreadyOwned = ownsTarget(m.sessionTargets[sessionKey], targetID)
		m.targetMu.Unlock()

		_, err = m.claimUnownedPage(ctx, sessionKey, *target)
		return err
	}(); err != nil {
		return nil, err
	}

	snap, err := m.CaptureScreenshot(ctx, sessionKey, false, targetID)
	if err != nil {
		return nil, err
	}
	res := *snap
	res.Adopted = !alreadyOwned
	res.SkippedNavigation = true
	return &res, nil
}

// AdoptMatchingTab finds and adopts the best unowned tab matching rawURL
// without reloading it.
func (m *SessionManager) AdoptMatchingTab(ctx context.Context, sessionKey, rawURL string) (*Snapshot, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, errors.New("url 必须是完整的 http 或 https 地址")
	}
	if err := m.EnsureBrowser(ctx); err != nil {
		return nil, err
	}

	unowned, err := m.ListUnownedTabs(ctx)
	if err != nil {
		return nil, err
	}
	bestID := ""
	bestScore := 0
	for _, tab := range unowned {
		if score := matchURLScore(tab.URL, rawURL); score > bestScore {
			bestScore = score
			bestID = tab.ID
		}
	}
	if bestID == "" {
		return nil, errors.New("未找到匹配该网址的未接管标签页")
	}
	return m.AdoptTab(ctx, sessionKey, bestID)
}

// DetachTab releases sessionKey's ownership of targetID without closing the
// underlying browser tab, so the user keeps their logged-in page intact.
func (m *SessionManager) DetachTab(ctx context.Context, sessionKey, targetID string) (*Snapshot, error) {
	targetID = strings.TrimSpace(targetID)
	if targetID == "" {
		return nil, errors.New("target_id is required")
	}

	releaseSession, err := m.acquireLock(ctx, sessionKey, false)
	if err != nil {
		return nil, err
	}
	defer releaseSession()

	nextActive, err := func() (string, error) {
		releasePage, err := m.acquireLock(ctx, sessionKey, true)
		if err != nil {
			return "", err
		}
		defer releasePage()

		pages, err := m.sessionPages(ctx, sessionKey, targetID)
		if err != nil {
			return "", err
		}

		m.targetMu.Lock()
		if !ownsTarget(m.sessionTargets[sessionKey], targetID) {
			m.targetMu.Unlock()
			return "", errors.New("指定的标签页不属于当前会话")
		}
		m.targetMu.Unlock()

		var livePage *PageTarget
		for i := range pages {
			if pages[i].ID == targetID {
				p := pages[i]
				livePage = &p
				break
			}
		}
		m.untagPageBestEffort(ctx, livePage)

		m.targetMu.Lock()
		var remaining []string
		for _, tid := range m.sessionTargets[sessionKey] {
			if tid != targetID {
				remaining = append(remaining, tid)
			}
		}
		if len(remaining) == 0 {
			delete(m.sessionTargets, sessionKey)
		} else {
			m.sessionTargets[sessionKey] = remaining
		}
		delete(m.adoptedTargets, targetID)
		if m.sessionActive[sessionKey] == targetID {
			if len(remaining) > 0 {
				m.sessionActive[sessionKey] = remaining[len(remaining)-1]
			} else {
				delete(m.sessionActive, sessionKey)
			}
		}
		next := m.sessionActive[sessionKey]
		m.targetMu.Unlock()
		m.persistTargets()
		return next, nil
	}()
	if err != nil {
		return nil, err
	}

	m.screenMu.Lock()
	delete(m.screenshots, sessionKey+"::"+targetID)
	m.screenMu.Unlock()

	if nextActive != "" {
		return m.CaptureScreenshot(ctx, sessionKey, false, nextActive)
	}

	m.screenMu.Lock()
	delete(m.screenshots, sessionKey)
	m.screenMu.Unlock()

	return &Snapshot{
		URL:            "",
		Title:          "",
		Screenshot:     "",
		MimeType:       "image/jpeg",
		Revision:       time.Now().UnixNano(),
		CapturedAt:     float64(time.Now().UnixNano()) / 1e9,
		SessionKey:     sessionKey,
		TargetID:       "",
		ActiveTargetID: "",
		Tabs:           []Tab{},
	}, nil
}

// resolveNavigatePage selects the best tab for NavigateWithOptions when no
// explicit targetID was pinned:
//  1. Prefer an already-owned tab of sessionKey matching urlStr's origin.
//  2. If allowAdopt is true, adopt the highest-scoring unowned tab matching
//     urlStr's origin (exact URL > path prefix > same origin).
//  3. Otherwise fall back to the session's active tab or create a new tab.
func (m *SessionManager) resolveNavigatePage(ctx context.Context, sessionKey, urlStr string, allowAdopt bool) (page *PageTarget, justAdopted bool, isAdoptedTab bool, err error) {
	releasePage, err := m.acquireLock(ctx, sessionKey, true)
	if err != nil {
		return nil, false, false, err
	}
	defer releasePage()

	if err := m.EnsureBrowser(ctx); err != nil {
		return nil, false, false, err
	}
	pages, err := m.sessionPages(ctx, sessionKey, "")
	if err != nil {
		return nil, false, false, err
	}

	pageByID := make(map[string]PageTarget, len(pages))
	for _, p := range pages {
		pageByID[p.ID] = p
	}

	// 1. Check already-owned tabs of this session for a same-origin match.
	m.targetMu.Lock()
	ownedIDs := append([]string(nil), m.sessionTargets[sessionKey]...)
	activeID := m.sessionActive[sessionKey]
	known := make(map[string]bool)
	for _, targets := range m.sessionTargets {
		for _, id := range targets {
			known[id] = true
		}
	}
	for id := range m.adopting {
		known[id] = true
	}

	var bestOwned *PageTarget
	bestOwnedScore := 0
	for _, id := range ownedIDs {
		p, ok := pageByID[id]
		if !ok {
			continue
		}
		score := matchURLScore(p.URL, urlStr)
		if score == 0 {
			continue
		}
		if score > bestOwnedScore || (score == bestOwnedScore && id == activeID) {
			cp := p
			bestOwned = &cp
			bestOwnedScore = score
		}
	}
	if bestOwned != nil {
		activeChanged := m.sessionActive[sessionKey] != bestOwned.ID
		m.sessionActive[sessionKey] = bestOwned.ID
		adoptedFlag := m.adoptedTargets[bestOwned.ID]
		m.targetMu.Unlock()
		if activeChanged {
			m.persistTargets()
			m.activateTargetBestEffort(ctx, bestOwned.ID)
		}
		return bestOwned, false, adoptedFlag, nil
	}
	m.targetMu.Unlock()

	// 2. Try adopting the best matching unowned tab for this origin.
	if allowAdopt {
		type scoredCandidate struct {
			page  PageTarget
			score int
			index int
		}
		var candidates []scoredCandidate
		for i, p := range pages {
			if known[p.ID] || !isAdoptablePage(p) {
				continue
			}
			if score := matchURLScore(p.URL, urlStr); score > 0 {
				candidates = append(candidates, scoredCandidate{page: p, score: score, index: i})
			}
		}
		sort.SliceStable(candidates, func(i, j int) bool {
			if candidates[i].score != candidates[j].score {
				return candidates[i].score > candidates[j].score
			}
			return candidates[i].index < candidates[j].index
		})
		for _, cand := range candidates {
			claimed, claimErr := m.claimUnownedPage(ctx, sessionKey, cand.page)
			if claimErr == nil && claimed != nil {
				return claimed, true, true, nil
			}
		}
	}

	// 3. Fallback: reuse session's active owned tab if present, else create a new page.
	m.targetMu.Lock()
	if active := m.sessionActive[sessionKey]; active != "" {
		if p, ok := pageByID[active]; ok {
			adoptedFlag := m.adoptedTargets[p.ID]
			m.targetMu.Unlock()
			cp := p
			return &cp, false, adoptedFlag, nil
		}
	}
	m.targetMu.Unlock()

	newPg, err := m.newPage(ctx)
	if err != nil {
		return nil, false, false, err
	}
	if err := m.tagPage(ctx, newPg, sessionKey); err != nil {
		bindErr := fmt.Errorf("bind browser session: %w", err)
		if cleanupErr := m.discardUnboundPage(ctx, newPg.ID); cleanupErr != nil {
			bindErr = errors.Join(bindErr, fmt.Errorf("清理新建浏览器标签页失败: %w", cleanupErr))
		}
		return nil, false, false, bindErr
	}
	m.targetMu.Lock()
	for owner, owned := range m.sessionTargets {
		if owner != sessionKey && ownsTarget(owned, newPg.ID) {
			m.targetMu.Unlock()
			return nil, false, false, errors.New("浏览器标签页已属于其他会话")
		}
	}
	if !ownsTarget(m.sessionTargets[sessionKey], newPg.ID) {
		m.sessionTargets[sessionKey] = append(m.sessionTargets[sessionKey], newPg.ID)
	}
	m.sessionActive[sessionKey] = newPg.ID
	m.targetMu.Unlock()
	m.persistTargets()
	return newPg, false, false, nil
}
