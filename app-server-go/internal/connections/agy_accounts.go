package connections

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"astrorder.dev/app-server/internal/agyaccounts"

	pb "astrorder.dev/contracts/gen/go/astrorder/sessiond/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	agyAccountsPath      = "/api/v1/agy-accounts"
	agyStateReadCacheTTL = 30 * time.Second
	agyStateStaleTTL     = 3 * time.Minute
	agyQuotaReadCacheTTL = 90 * time.Second
	agyQuotaStaleTTL     = 15 * time.Minute
)

// agyQuotaQueryPaused can disable outbound AGY account quota probes in tests or
// emergencies. By default it stays enabled while strictly restricting probes to
// the currently active logged-in account via the unmodified official CLI
// (`AntigravityQuotaRead` / `agy -p '/usage'`) without copying OAuth tokens or
// probing inactive accounts.
var agyQuotaQueryPaused = false

var (
	agySwitchBusyRetryInterval = 350 * time.Millisecond
	agySwitchBusyRetryTimeout  = 12 * time.Second
)

func isRuntimeBusyError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(status.Convert(err).Message())
	return strings.Contains(msg, "runtime activity is not confirmed idle")
}

var (
	errInvalidAgyResponse = errors.New("invalid AGY response")
	errAgyVaultList       = errors.New("unable to list AGY vault")
)

type agyReadCache struct {
	mu        sync.Mutex
	entries   map[string]cachedAgyRead
	inFlight  map[string]*agyReadFlight
	envGen    map[string]uint64
	globalGen uint64
}

type cachedAgyRead struct {
	envID      string
	out        *pb.AgyAccountResponse
	freshUntil time.Time
	staleUntil time.Time
}

type agyReadFlight struct {
	envID  string
	done   chan struct{}
	cancel context.CancelFunc
	out    *pb.AgyAccountResponse
	err    error
}

func (c *agyReadCache) invalidate(envID string) {
	c.mu.Lock()
	if c.envGen == nil {
		c.envGen = make(map[string]uint64)
	}
	var cancels []context.CancelFunc
	if envID == "" {
		c.globalGen++
		c.entries = nil
		for _, flight := range c.inFlight {
			if flight != nil && flight.cancel != nil {
				cancels = append(cancels, flight.cancel)
			}
		}
		c.inFlight = nil
		c.mu.Unlock()
		for _, cancel := range cancels {
			cancel()
		}
		return
	}
	c.envGen[envID]++
	for k, entry := range c.entries {
		if entry.envID == envID {
			delete(c.entries, k)
		}
	}
	for k, flight := range c.inFlight {
		if flight.envID == envID {
			if flight.cancel != nil {
				cancels = append(cancels, flight.cancel)
			}
			delete(c.inFlight, k)
		}
	}
	c.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

func (c *agyReadCache) startFlightLocked(
	key string,
	cacheEnv string,
	freshTTL time.Duration,
	staleTTL time.Duration,
	fn func(context.Context) (*pb.AgyAccountResponse, error),
) *agyReadFlight {
	if c.inFlight == nil {
		c.inFlight = make(map[string]*agyReadFlight)
	}
	gen := c.envGen[cacheEnv]
	globalGen := c.globalGen
	// Detach cancellation of one waiting HTTP caller from the shared upstream probe,
	// while keeping the bounded 95s deadline and allowing account-switch invalidation
	// to cancel obsolete probes promptly so they do not hold daemon runtime activity.
	callCtx, cancel := context.WithTimeout(context.Background(), 95*time.Second)
	flight := &agyReadFlight{envID: cacheEnv, done: make(chan struct{}), cancel: cancel}
	c.inFlight[key] = flight
	go func() {
		defer cancel()
		out, err := fn(callCtx)

		c.mu.Lock()
		if c.inFlight[key] == flight {
			delete(c.inFlight, key)
		}
		if err == nil && freshTTL > 0 && cacheEnv != "" && c.envGen[cacheEnv] == gen && c.globalGen == globalGen {
			if c.entries == nil {
				c.entries = make(map[string]cachedAgyRead)
			}
			now := time.Now()
			effectiveStale := staleTTL
			if effectiveStale < freshTTL {
				effectiveStale = freshTTL
			}
			c.entries[key] = cachedAgyRead{
				envID:      cacheEnv,
				out:        out,
				freshUntil: now.Add(freshTTL),
				staleUntil: now.Add(effectiveStale),
			}
		}
		flight.out = out
		flight.err = err
		close(flight.done)
		c.mu.Unlock()
	}()
	return flight
}

func (c *agyReadCache) run(
	ctx context.Context,
	key string,
	cacheEnv string,
	freshTTL time.Duration,
	staleTTL time.Duration,
	bypassCache bool,
	fn func(context.Context) (*pb.AgyAccountResponse, error),
) (*pb.AgyAccountResponse, error) {
	now := time.Now()
	c.mu.Lock()
	var staleEntry *cachedAgyRead
	if !bypassCache && freshTTL > 0 && cacheEnv != "" {
		if entry, ok := c.entries[key]; ok {
			if now.Before(entry.freshUntil) {
				c.mu.Unlock()
				return entry.out, nil
			}
			if now.Before(entry.staleUntil) {
				// Stale-while-revalidate: serve the last good snapshot immediately
				// and refresh asynchronously in the background (coalesced via inFlight).
				if _, running := c.inFlight[key]; !running {
					c.startFlightLocked(key, cacheEnv, freshTTL, staleTTL, fn)
				}
				c.mu.Unlock()
				return entry.out, nil
			}
			copyEntry := entry
			staleEntry = &copyEntry
		}
	}
	flight, ok := c.inFlight[key]
	if !ok {
		flight = c.startFlightLocked(key, cacheEnv, freshTTL, staleTTL, fn)
	}
	c.mu.Unlock()

	select {
	case <-flight.done:
		if flight.err != nil && !bypassCache && staleEntry != nil {
			return staleEntry.out, nil
		}
		return flight.out, flight.err
	case <-ctx.Done():
		if !bypassCache && staleEntry != nil {
			return staleEntry.out, nil
		}
		return nil, ctx.Err()
	}
}

type agyAccountTarget struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (h *Handler) agyAccountTargets(ctx context.Context) ([]agyAccountTarget, error) {
	agents, err := h.store.ListCurrentAgents(ctx)
	if err != nil {
		return nil, err
	}
	items := []agyAccountTarget{}
	seen := map[string]bool{}
	for _, agent := range agents {
		if agent["kind"] != "antigravity" && agent["kind"] != "antigravity-ssh" {
			continue
		}
		id, _ := agent["connection_id"].(string)
		if id == "" {
			id = "local"
		}
		if seen[id] {
			continue
		}
		enabled, present, err := h.store.GetAgentConnectionChoice(ctx, id+":antigravity")
		if err != nil {
			return nil, err
		}
		if present && !enabled {
			continue
		}
		name, _ := agent["name"].(string)
		if id == "local" {
			name = "AGY · 本机"
		} else {
			row, err := h.store.GetSSHConnection(ctx, id)
			if err != nil {
				return nil, err
			}
			if row == nil {
				continue
			}
			if label, _ := row["display_name"].(string); label != "" {
				name = "AGY · " + label
			}
		}
		seen[id] = true
		items = append(items, agyAccountTarget{ID: id, Name: name})
	}
	return items, nil
}

func matchesAgyAccounts(path string) bool {
	return path == agyAccountsPath || path == agyAccountsPath+"/targets" || path == agyAccountsPath+"/import"
}

func decodeAgyBody(w http.ResponseWriter, r *http.Request, maxBytes int64, body any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	decoder.DisallowUnknownFields()
	return decoder.Decode(body) == nil && decoder.Decode(new(any)) == io.EOF
}

func (h *Handler) storeAgyCredential(w http.ResponseWriter, name string, credential []byte) {
	name = strings.TrimSpace(name)
	if !validAgyName(name) {
		writeError(w, http.StatusUnprocessableEntity, "invalid_name", "请填写 1–64 字的账号名称")
		return
	}
	id, err := h.agyVault.Save(name, credential)
	if errors.Is(err, agyaccounts.ErrInvalidCredential) {
		writeError(w, http.StatusUnprocessableEntity, "invalid_credential", err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "vault_error", "无法保存 AGY 账号")
		return
	}
	h.agyReadCache.invalidate("")
	writeJSON(w, http.StatusOK, map[string]any{"account_id": id})
}

func validAgyName(name string) bool {
	return name != "" && utf8.ValidString(name) && utf8.RuneCountInString(name) <= 64
}

func writeAgyReadError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errInvalidAgyResponse):
		writeError(w, http.StatusBadGateway, "agy_account_response", "AGY 操作响应无效")
		return
	case errors.Is(err, errAgyVaultList):
		writeError(w, http.StatusInternalServerError, "vault_error", "无法读取已保存的 AGY 账号")
		return
	}
	message := status.Convert(err).Message()
	code := http.StatusConflict
	switch status.Code(err) {
	case codes.Unimplemented:
		code, message = http.StatusNotImplemented, "小内核或所选 SSH 连接方式暂不支持 AGY 账号管理"
	case codes.InvalidArgument:
		code, message = http.StatusUnprocessableEntity, "请更新小内核后重试 AGY 账号操作，或检查目标环境设置"
	case codes.DeadlineExceeded, codes.Canceled, codes.Unavailable:
		code, message = http.StatusBadGateway, "AGY 操作结果未确认，请刷新账号状态"
	default:
		if isRuntimeBusyError(err) {
			message = "AGY 运行时当前仍有后台请求未结束（runtime activity is not confirmed idle），请稍后重试；若反复出现，请在系统托盘更新或重启小内核后再切换"
		}
	}
	writeError(w, code, "agy_account_operation", message)
}

func (h *Handler) readAgyState(ctx context.Context, envID string, target *pb.RuntimeTarget, freshRead bool) (string, error) {
	stateReq := &pb.AgyAccountRequest{
		Target: target,
		Action: pb.AgyAccountAction_AGY_ACCOUNT_ACTION_READ_STATE,
	}
	out, err := h.agyReadCache.run(ctx, "state:"+envID, envID, agyStateReadCacheTTL, agyStateStaleTTL, freshRead, func(callCtx context.Context) (*pb.AgyAccountResponse, error) {
		return h.client.Runtime.ManageAgyAccount(callCtx, stateReq)
	})
	if err != nil {
		return "", err
	}
	result := out.GetResult()
	if result.GetSchema() != "astrorder.agy-account-vault-result.v1" || !json.Valid(result.GetUtf8Json()) {
		return "", errInvalidAgyResponse
	}
	var state struct {
		Identity string `json:"identity"`
	}
	if json.Unmarshal(result.Utf8Json, &state) != nil {
		return "", errInvalidAgyResponse
	}
	if state.Identity == "" {
		return "", nil
	}
	entries, err := h.agyVault.List()
	if err != nil {
		return "", errAgyVaultList
	}
	for _, entry := range entries {
		if entry.Identity == state.Identity {
			return entry.ID, nil
		}
	}
	return "current", nil
}

func (h *Handler) readActiveAgyQuota(ctx context.Context, envID, currentID string, target *pb.RuntimeTarget, freshRead bool) ([]byte, error) {
	out, err := h.agyReadCache.run(ctx, "quota:"+envID+":"+currentID, envID, agyQuotaReadCacheTTL, agyQuotaStaleTTL, freshRead, func(callCtx context.Context) (*pb.AgyAccountResponse, error) {
		resp, err := h.client.Runtime.QueryNative(callCtx, &pb.NativeQueryRequest{
			Target: target,
			Query: &pb.NativeQueryRequest_AntigravityQuotaRead{
				AntigravityQuotaRead: &pb.AntigravityQuotaReadQuery{},
			},
		})
		if err != nil {
			return nil, err
		}
		rawBytes := resp.GetResult().GetUtf8Json()
		if len(rawBytes) == 0 || !json.Valid(rawBytes) {
			return nil, errInvalidAgyResponse
		}
		var raw struct {
			Plan     string `json:"plan"`
			PlanName string `json:"plan_name"`
			TierID   string `json:"tier_id"`
			AsOf     string `json:"as_of"`
			Groups   []struct {
				Name    string           `json:"name"`
				Buckets []map[string]any `json:"buckets"`
			} `json:"groups"`
		}
		if json.Unmarshal(rawBytes, &raw) != nil {
			return nil, errInvalidAgyResponse
		}
		if len(raw.Groups) == 0 {
			return nil, status.Error(codes.FailedPrecondition, "AGY 未返回可用的额度数据，请检查目标环境登录状态")
		}
		for i := range raw.Groups {
			if raw.Groups[i].Buckets == nil {
				raw.Groups[i].Buckets = []map[string]any{}
			}
		}
		plan := strings.TrimSpace(raw.Plan)
		if plan == "" {
			plan = strings.TrimSpace(raw.PlanName)
		}
		asOf := strings.TrimSpace(raw.AsOf)
		if asOf == "" {
			asOf = time.Now().UTC().Format(time.RFC3339Nano)
		}
		payload := map[string]any{
			"groups": raw.Groups,
			"as_of":  asOf,
		}
		if plan != "" {
			payload["plan"] = plan
		}
		if tierID := strings.TrimSpace(raw.TierID); tierID != "" {
			payload["tier_id"] = tierID
		}
		normalized, err := json.Marshal(payload)
		if err != nil {
			return nil, errInvalidAgyResponse
		}
		return &pb.AgyAccountResponse{
			Result: &pb.NativeJson{
				Schema:   "astrorder.agy-account-vault-result.v1",
				Utf8Json: normalized,
			},
		}, nil
	})
	if err != nil {
		return nil, err
	}
	return out.GetResult().GetUtf8Json(), nil
}

func (h *Handler) handleAgyAccounts(w http.ResponseWriter, r *http.Request, path string) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 95*time.Second)
	defer cancel()

	switch path {
	case agyAccountsPath + "/import":
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "invalid_method", "请求方式无效")
			return
		}
		var body struct {
			Name       string `json:"name"`
			Credential string `json:"credential"`
		}
		// JSON string escaping can expand the raw credential by up to 6x.
		if !decodeAgyBody(w, r, 6*agyaccounts.MaxImportBytes+2048, &body) {
			writeError(w, http.StatusUnprocessableEntity, "invalid_parameters", agyaccounts.ErrInvalidCredential.Error())
			return
		}
		credential, err := agyaccounts.ImportCredential([]byte(body.Credential))
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid_credential", err.Error())
			return
		}
		h.storeAgyCredential(w, body.Name, credential)
		return
	case agyAccountsPath + "/targets":
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "invalid_method", "请求方式无效")
			return
		}
		items, err := h.agyAccountTargets(ctx)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "store_error", "无法读取 AGY 环境")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
		return
	}

	envID := r.URL.Query().Get("environment_id")
	accountID := r.URL.Query().Get("account_id")
	if r.Method == http.MethodGet && envID == "" && accountID == "" {
		items, err := h.agyVault.List()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "vault_error", "无法读取已保存的 AGY 账号")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
		return
	}

	req := &pb.AgyAccountRequest{Action: pb.AgyAccountAction_AGY_ACCOUNT_ACTION_READ_STATE}
	var name string
	switch r.Method {
	case http.MethodGet:
		if accountID != "" {
			if agyQuotaQueryPaused {
				writeError(w, http.StatusServiceUnavailable, "agy_quota_paused", "AGY 账号额度查询已暂停（遵循 Google 使用政策）")
				return
			}
			req.Action, req.AccountId = pb.AgyAccountAction_AGY_ACCOUNT_ACTION_READ_QUOTA, accountID
		}
	case http.MethodPost:
		var body struct {
			Action        string `json:"action"`
			Name          string `json:"name"`
			AccountID     string `json:"account_id"`
			ConfirmActive bool   `json:"confirm_active"`
		}
		if !decodeAgyBody(w, r, 2048, &body) {
			writeError(w, http.StatusUnprocessableEntity, "invalid_parameters", "账号操作参数无效")
			return
		}
		switch body.Action {
		case "save":
			name = strings.TrimSpace(body.Name)
			if !validAgyName(name) {
				writeError(w, http.StatusUnprocessableEntity, "invalid_name", "请填写 1–64 字的账号名称")
				return
			}
			req.Action = pb.AgyAccountAction_AGY_ACCOUNT_ACTION_CAPTURE_CREDENTIAL
		case "switch":
			if body.AccountID == "" || body.AccountID == "current" {
				writeError(w, http.StatusUnprocessableEntity, "invalid_account", "请选择已保存的 AGY 账号")
				return
			}
			req.Action, req.AccountId, req.ConfirmActive = pb.AgyAccountAction_AGY_ACCOUNT_ACTION_APPLY_CREDENTIAL, body.AccountID, body.ConfirmActive
		default:
			writeError(w, http.StatusUnprocessableEntity, "invalid_action", "不支持的账号操作")
			return
		}
	default:
		writeError(w, http.StatusMethodNotAllowed, "invalid_method", "请求方式无效")
		return
	}

	if h.client == nil || h.client.Runtime == nil {
		writeError(w, http.StatusServiceUnavailable, "daemon_unavailable", "小内核连接不可用")
		return
	}
	items, err := h.agyAccountTargets(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "无法读取 AGY 环境")
		return
	}
	if !slices.ContainsFunc(items, func(item agyAccountTarget) bool { return item.ID == envID }) {
		writeError(w, http.StatusNotFound, "agent_not_found", "所选 AGY 环境未接入")
		return
	}
	var sshConn map[string]any
	if envID != "local" {
		sshConn, err = h.store.GetSSHConnection(ctx, envID)
		if err != nil || sshConn == nil {
			writeError(w, http.StatusNotFound, "connection_not_found", "找不到所选 AGY 环境")
			return
		}
		executable := RuntimeExecutable(ctx, h.executables, "antigravity", sshConn)
		if executable == nil {
			writeError(w, http.StatusBadGateway, "executable_unresolved", "未找到目标环境的 AGY 命令")
			return
		}
		sshConn = withResolvedExecutable(sshConn, "antigravity", *executable)
	}
	target := runtimeTarget("antigravity", &envID, sshConn)
	freshRead := r.URL.Query().Get("fresh") == "1" || r.URL.Query().Get("refresh") == "1"
	switch req.Action {
	case pb.AgyAccountAction_AGY_ACCOUNT_ACTION_READ_STATE:
		currentID, err := h.readAgyState(ctx, envID, target, freshRead)
		if err != nil {
			writeAgyReadError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"current_account_id": currentID,
			"quota_supported":    !agyQuotaQueryPaused,
			"quota_paused":       agyQuotaQueryPaused,
			"quota_current_only": true,
		})
		return
	case pb.AgyAccountAction_AGY_ACCOUNT_ACTION_READ_QUOTA:
		currentID, err := h.readAgyState(ctx, envID, target, freshRead)
		if err != nil {
			writeAgyReadError(w, err)
			return
		}
		if currentID == "" {
			writeError(w, http.StatusConflict, "not_logged_in", "目标环境尚未登录 AGY")
			return
		}
		if accountID != "current" && accountID != currentID {
			writeError(w, http.StatusForbidden, "agy_current_account_only", "仅支持查询当前在用 AGY 账号的额度，不探测非活跃账号")
			return
		}
		quotaJSON, err := h.readActiveAgyQuota(ctx, envID, currentID, target, freshRead)
		if err != nil {
			writeAgyReadError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, json.RawMessage(quotaJSON))
		return
	}

	if req.Action == pb.AgyAccountAction_AGY_ACCOUNT_ACTION_APPLY_CREDENTIAL && req.AccountId != "" && req.AccountId != "current" {
		req.Credential, err = h.agyVault.Credential(req.AccountId)
		if errors.Is(err, agyaccounts.ErrNotFound) {
			writeError(w, http.StatusNotFound, "account_not_found", err.Error())
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "vault_error", "无法读取 AGY 账号凭证")
			return
		}
	}
	req.Target = target
	var out *pb.AgyAccountResponse
	if req.Action == pb.AgyAccountAction_AGY_ACCOUNT_ACTION_APPLY_CREDENTIAL {
		// Cancel any stale-while-revalidate state/quota probes on this target before
		// asking session-daemon to stop and switch accounts, so opening the switcher
		// does not collide with its own background probe.
		h.agyReadCache.invalidate(envID)
		deadline := time.Now().Add(agySwitchBusyRetryTimeout)
		for {
			out, err = h.client.Runtime.ManageAgyAccount(ctx, req)
			if err == nil || !isRuntimeBusyError(err) || time.Now().After(deadline) {
				break
			}
			wait := agySwitchBusyRetryInterval
			if rem := time.Until(deadline); rem < wait {
				wait = rem
			}
			if wait <= 0 {
				break
			}
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				err = ctx.Err()
			case <-timer.C:
			}
			if ctx.Err() != nil {
				break
			}
		}
	} else {
		out, err = h.client.Runtime.ManageAgyAccount(ctx, req)
	}
	if err != nil {
		writeAgyReadError(w, err)
		return
	}
	if req.Action == pb.AgyAccountAction_AGY_ACCOUNT_ACTION_CAPTURE_CREDENTIAL {
		h.storeAgyCredential(w, name, out.GetCredential())
		return
	}
	result := out.GetResult()
	if result.GetSchema() != "astrorder.agy-account-vault-result.v1" || !json.Valid(result.GetUtf8Json()) {
		writeError(w, http.StatusBadGateway, "agy_account_response", "AGY 操作响应无效")
		return
	}
	if req.Action == pb.AgyAccountAction_AGY_ACCOUNT_ACTION_APPLY_CREDENTIAL {
		var applied struct {
			AccountID string `json:"account_id"`
		}
		if json.Unmarshal(result.Utf8Json, &applied) != nil || applied.AccountID != req.AccountId {
			writeError(w, http.StatusBadGateway, "agy_account_response", "AGY 切换结果未确认")
			return
		}
		h.agyReadCache.invalidate(envID)
		attachErr := h.changeEnvironmentAgent(ctx, envID, "antigravity", "connect", false)
		writeJSON(w, http.StatusOK, map[string]any{"account_id": applied.AccountID, "restarted": attachErr == nil})
	}
}
