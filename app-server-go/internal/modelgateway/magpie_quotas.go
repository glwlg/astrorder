package modelgateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type magpieCatalogModel struct {
	ID    string `json:"id"`
	Owner string `json:"owned_by"`
}

func decodeMagpieModels(body io.Reader) ([]magpieCatalogModel, error) {
	var list struct {
		Data []magpieCatalogModel `json:"data"`
	}
	raw, err := io.ReadAll(io.LimitReader(body, (10<<20)+1))
	if err != nil || len(raw) > 10<<20 {
		return nil, fmt.Errorf("model response too large")
	}
	if err = json.Unmarshal(raw, &list); err != nil || list.Data == nil {
		return nil, fmt.Errorf("invalid model list")
	}
	return list.Data, nil
}

type magpieQuotaWindow struct {
	Name      string     `json:"name"`
	Used      *float64   `json:"used,omitempty"`
	Remaining *float64   `json:"remaining,omitempty"`
	ResetsAt  *time.Time `json:"resetsAt,omitempty"`
	Unlimited bool       `json:"unlimited,omitempty"`
	Display   string     `json:"display,omitempty"`
	Text      bool       `json:"text,omitempty"`
	Balance   *float64   `json:"balance,omitempty"`
}
type magpieQuota struct {
	Provider     string              `json:"provider"`
	Name         string              `json:"name"`
	Kind         string              `json:"kind"`
	User         string              `json:"user,omitempty"`
	Plan         string              `json:"plan,omitempty"`
	Alias        string              `json:"alias,omitempty"`
	From         string              `json:"from,omitempty"`
	Windows      []magpieQuotaWindow `json:"windows"`
	Balance      string              `json:"balance,omitempty"`
	Error        string              `json:"error,omitempty"`
	AsOf         *time.Time          `json:"asOf,omitempty"`
	ReadAt       *time.Time          `json:"readAt,omitempty"`
	ReadDeferred bool                `json:"readDeferred,omitempty"`
	Last         bool                `json:"last,omitempty"`
}

const (
	magpieQuotaFreshTTL    = 90 * time.Second
	magpieQuotaStaleTTL    = 2 * time.Hour
	magpieQuotaCallTimeout = 20 * time.Second
	magpieModelsFreshTTL   = 5 * time.Minute
	magpieModelsStaleTTL   = 2 * time.Hour
)

func magpieCacheKey(cfg GatewayConfig) string {
	return strings.TrimSpace(cfg.InferenceURL) + "\x00" + strings.TrimSpace(cfg.APIKey)
}

func (h *Handler) fetchMagpieQuotasDirect(ctx context.Context, cfg GatewayConfig) ([]magpieQuota, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://magpie.local/", nil)
	if err != nil {
		return nil, err
	}
	var list struct {
		Data []magpieQuota `json:"data"`
	}
	if err := h.readMagpie(req, cfg, "quotas", url.Values{}, &list); err != nil {
		return nil, err
	}
	if list.Data == nil {
		list.Data = []magpieQuota{}
	}
	return list.Data, nil
}

func (h *Handler) runMagpieQuotaFlight(cacheKey string, cfg GatewayConfig, flight *magpieQuotaFlight) {
	baseCtx := h.bgCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	qCtx, cancel := context.WithTimeout(baseCtx, magpieQuotaCallTimeout)
	defer cancel()

	items, err := h.fetchMagpieQuotasDirect(qCtx, cfg)
	completedAt := time.Now()

	h.magpieQuotaMu.Lock()
	if err == nil {
		if h.magpieQuotaCache == nil {
			h.magpieQuotaCache = make(map[string]cachedMagpieQuotas)
		}
		h.magpieQuotaCache[cacheKey] = cachedMagpieQuotas{
			items:      items,
			freshUntil: completedAt.Add(magpieQuotaFreshTTL),
			staleUntil: completedAt.Add(magpieQuotaStaleTTL),
		}
	}
	flight.items = items
	flight.err = err
	if h.magpieQuotaFlights[cacheKey] == flight {
		delete(h.magpieQuotaFlights, cacheKey)
	}
	close(flight.done)
	h.magpieQuotaMu.Unlock()
}

func (h *Handler) magpieQuotas(r *http.Request, cfg GatewayConfig) ([]magpieQuota, error) {
	forceRefresh := r != nil && (r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("refresh") == "true")
	cacheKey := magpieCacheKey(cfg)
	now := time.Now()

	h.magpieQuotaMu.Lock()
	cached, hasCached := h.magpieQuotaCache[cacheKey]
	if !forceRefresh && hasCached && now.Before(cached.staleUntil) {
		isFresh := now.Before(cached.freshUntil)
		var bgFlight *magpieQuotaFlight
		if !isFresh {
			if h.magpieQuotaFlights == nil {
				h.magpieQuotaFlights = make(map[string]*magpieQuotaFlight)
			}
			if _, inFlight := h.magpieQuotaFlights[cacheKey]; !inFlight {
				bgFlight = &magpieQuotaFlight{done: make(chan struct{})}
				h.magpieQuotaFlights[cacheKey] = bgFlight
			}
		}
		items := cached.items
		h.magpieQuotaMu.Unlock()
		if bgFlight != nil {
			go h.runMagpieQuotaFlight(cacheKey, cfg, bgFlight)
		}
		return items, nil
	}

	if h.magpieQuotaFlights == nil {
		h.magpieQuotaFlights = make(map[string]*magpieQuotaFlight)
	}
	if !forceRefresh {
		if existing, ok := h.magpieQuotaFlights[cacheKey]; ok {
			h.magpieQuotaMu.Unlock()
			select {
			case <-existing.done:
				if existing.err != nil && hasCached {
					return cached.items, nil
				}
				return existing.items, existing.err
			case <-r.Context().Done():
				if hasCached {
					return cached.items, nil
				}
				return nil, r.Context().Err()
			}
		}
	}
	flight := &magpieQuotaFlight{done: make(chan struct{})}
	if !forceRefresh {
		h.magpieQuotaFlights[cacheKey] = flight
	}
	h.magpieQuotaMu.Unlock()

	go h.runMagpieQuotaFlight(cacheKey, cfg, flight)

	select {
	case <-flight.done:
		if flight.err != nil && !forceRefresh && hasCached {
			return cached.items, nil
		}
		return flight.items, flight.err
	case <-r.Context().Done():
		if !forceRefresh && hasCached {
			return cached.items, nil
		}
		return nil, r.Context().Err()
	}
}

func (h *Handler) cachedMagpieModels(ctx context.Context, cfg GatewayConfig, endpoint string) ([]magpieCatalogModel, int, error) {
	cacheKey := magpieCacheKey(cfg)
	now := time.Now()
	h.magpieQuotaMu.Lock()
	if entry, ok := h.magpieModelsCache[cacheKey]; ok && now.Before(entry.freshUntil) {
		items := entry.items
		h.magpieQuotaMu.Unlock()
		return items, http.StatusOK, nil
	}
	h.magpieQuotaMu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, http.StatusBadGateway, fmt.Errorf("Magpie 模型地址无效")
	}
	if cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}
	resp, err := h.httpClient.Do(req)
	if err != nil {
		h.magpieQuotaMu.Lock()
		if entry, ok := h.magpieModelsCache[cacheKey]; ok && now.Before(entry.staleUntil) {
			items := entry.items
			h.magpieQuotaMu.Unlock()
			return items, http.StatusOK, nil
		}
		h.magpieQuotaMu.Unlock()
		return nil, http.StatusBadGateway, fmt.Errorf("Magpie 模型列表读取失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, fmt.Errorf("Magpie 模型列表返回 HTTP %d", resp.StatusCode)
	}
	models, err := decodeMagpieModels(resp.Body)
	if err != nil {
		return nil, http.StatusBadGateway, fmt.Errorf("Magpie 模型列表格式无效")
	}
	h.magpieQuotaMu.Lock()
	if h.magpieModelsCache == nil {
		h.magpieModelsCache = make(map[string]cachedMagpieModels)
	}
	h.magpieModelsCache[cacheKey] = cachedMagpieModels{
		items:      models,
		freshUntil: time.Now().Add(magpieModelsFreshTTL),
		staleUntil: time.Now().Add(magpieModelsStaleTTL),
	}
	h.magpieQuotaMu.Unlock()
	return models, http.StatusOK, nil
}
func (h *Handler) handleGetMagpieQuotas(w http.ResponseWriter, r *http.Request) {
	cfg, err := GetGatewayConfig(r.Context(), h.store)
	if err != nil {
		writeError(w, 500, "config_error", err.Error())
		return
	}
	if cfg.GatewayType != "magpie" {
		writeJSON(w, 200, map[string]any{"gatewayType": cfg.GatewayType, "data": []magpieQuota{}})
		return
	}
	qs, err := h.magpieQuotas(r, cfg)
	if err != nil {
		writeError(w, 502, "upstream_error", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"gatewayType": "magpie", "data": qs})
}
func (h *Handler) serveMagpieModelQuota(w http.ResponseWriter, r *http.Request, cfg GatewayConfig, model, agentID string) {
	qs, err := h.magpieQuotas(r, cfg)
	if err != nil {
		if h.shouldTryAntigravityNative(r.Context(), model, agentID) {
			if native, ok := h.serveAntigravityNativeModelQuota(r.Context(), model, agentID); ok {
				writeJSON(w, 200, native)
				return
			}
		}
		writeError(w, 502, "upstream_error", err.Error())
		return
	}
	provider, candidate, qualified := strings.Cut(model, "/")
	// Native bindings carry the runtime/gateway provider before an already-qualified model ID.
	if nested, rest, ok := strings.Cut(candidate, "/"); qualified && ok && (provider == "magpie" || provider == "antigravity" || provider == "grok" || provider == nested) {
		provider, candidate = nested, rest
	}
	if !qualified {
		candidate = model
		// Resolve unqualified models from the catalog rather than guessing the provider.
		endpoint, err := magpieEndpoint(cfg, "")
		if err != nil {
			if h.shouldTryAntigravityNative(r.Context(), model, agentID) {
				if native, ok := h.serveAntigravityNativeModelQuota(r.Context(), model, agentID); ok {
					writeJSON(w, 200, native)
					return
				}
			}
			writeError(w, 502, "upstream_error", err.Error())
			return
		}
		endpoint = strings.TrimSuffix(endpoint, "/magpie/") + "/models"
		models, statusCode, err := h.cachedMagpieModels(r.Context(), cfg, endpoint)
		if err != nil {
			if statusCode != http.StatusOK && h.shouldTryAntigravityNative(r.Context(), model, agentID) {
				if native, ok := h.serveAntigravityNativeModelQuota(r.Context(), model, agentID); ok {
					writeJSON(w, 200, native)
					return
				}
			}
			writeError(w, 502, "upstream_error", err.Error())
			return
		}
		for _, m := range models {
			if m.ID == model || strings.HasSuffix(m.ID, "/"+model) {
				provider = m.Owner
				if p, _, ok := strings.Cut(m.ID, "/"); ok {
					provider = p
				}
				break
			}
		}
		if provider == "" || provider == model {
			if h.shouldTryAntigravityNative(r.Context(), model, agentID) {
				if native, ok := h.serveAntigravityNativeModelQuota(r.Context(), model, agentID); ok {
					writeJSON(w, 200, native)
					return
				}
			}
			writeJSON(w, 200, map[string]any{"model": candidate, "providers": []string{}, "reports": []any{}, "accounts": []any{}})
			return
		}
	}
	accounts := []map[string]any{}
	reports := []map[string]any{}
	providers := []string{}
	for i, q := range qs {
		if q.Provider != provider {
			continue
		}
		if len(providers) == 0 {
			providers = append(providers, provider)
		}
		custom := []map[string]any{}
		compat := map[string]any{}
		for _, win := range q.Windows {
			if win.Unlimited || win.Text || win.Balance != nil || win.Used == nil {
				continue
			}
			row := map[string]any{"label": win.Name, "percent": *win.Used}
			if win.ResetsAt != nil {
				row["resetAt"] = win.ResetsAt.UnixMilli()
			}
			custom = append(custom, row)
			name := strings.ToLower(strings.ReplaceAll(win.Name, " ", ""))
			percentKey, resetKey := "", ""
			switch name {
			case "5h", "5hour", "5hours":
				percentKey = "shortPercent"
				resetKey = "shortResetAt"
			case "7d", "7day", "7days", "week", "weekly":
				percentKey = "weeklyPercent"
				resetKey = "weeklyResetAt"
			}
			if percentKey != "" {
				compat[percentKey] = *win.Used
				if win.ResetsAt != nil {
					compat[resetKey] = win.ResetsAt.UnixMilli()
				}
			}
		}
		label := q.Alias
		if label == "" {
			label = q.User
		}
		if label == "" {
			label = q.Name
		}
		var quota any
		if len(custom) > 0 {
			compat["customWindows"] = custom
			quota = compat
		}
		account := map[string]any{
			"id": fmt.Sprintf("%s/%s/%d", q.Provider, q.User, i), "email": q.User,
			"logLabel": label, "plan": q.Plan, "error": q.Error, "last": q.Last,
			"readDeferred": q.ReadDeferred, "quota": quota,
		}
		if q.AsOf != nil {
			account["asOf"] = q.AsOf
		}
		if q.ReadAt != nil {
			account["readAt"] = q.ReadAt
		}
		accounts = append(accounts, account)
	}
	if len(accounts) == 0 && len(reports) == 0 && h.shouldTryAntigravityNative(r.Context(), model, agentID) {
		if native, ok := h.serveAntigravityNativeModelQuota(r.Context(), model, agentID); ok {
			writeJSON(w, 200, native)
			return
		}
	}
	writeJSON(w, 200, map[string]any{"model": candidate, "providers": providers, "reports": reports, "accounts": accounts})
}
