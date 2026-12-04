package colab

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	xssiPrefix         = ")]}'\n"
	colabClientAgent   = "colab-cli"
	headerClientAgent  = "X-Colab-Client-Agent"
	headerXSRFToken    = "X-Goog-Colab-Token"
	headerColabTunnel  = "X-Colab-Tunnel"
	colabTunnelValue   = "Google"
	headerProxyToken   = "X-Colab-Runtime-Proxy-Token"
	colabWebBaseFormat = "https://colab.research.google.com/#create=true"
)

// Client talks directly to Google Colab's official tunnel and public REST control planes.
type Client struct {
	auth       *AuthManager
	domain     string
	paAPI      string
	publicAPI  string
	httpClient func() *http.Client
}

func NewClient(auth *AuthManager, domain, paAPI, publicAPI string, clientFn func() *http.Client) *Client {
	if strings.TrimSpace(domain) == "" {
		domain = defaultColabDomain
	}
	if strings.TrimSpace(paAPI) == "" {
		paAPI = defaultColabPAAPI
	}
	if strings.TrimSpace(publicAPI) == "" {
		publicAPI = defaultColabPublicAPI
	}
	return &Client{
		auth:       auth,
		domain:     strings.TrimRight(domain, "/"),
		paAPI:      strings.TrimRight(paAPI, "/"),
		publicAPI:  strings.TrimRight(publicAPI, "/"),
		httpClient: clientFn,
	}
}

func stripXSSI(raw string) string {
	if strings.HasPrefix(raw, xssiPrefix) {
		return strings.TrimSpace(raw[len(xssiPrefix):])
	}
	if strings.HasPrefix(raw, ")]}'") {
		if idx := strings.IndexByte(raw, '\n'); idx >= 0 {
			return strings.TrimSpace(raw[idx+1:])
		}
	}
	return strings.TrimSpace(raw)
}

func classifyHTTPStatus(status int, body string, requestingAccelerator bool) ErrorCategory {
	lower := strings.ToLower(body)
	switch {
	case status == http.StatusUnauthorized:
		return ErrCategoryAuth
	case status == http.StatusForbidden:
		if strings.Contains(lower, "quota") || strings.Contains(lower, "denylisted") || strings.Contains(lower, "usage limit") {
			return ErrCategoryQuotaOrEntitlement
		}
		return ErrCategoryAuth
	case status == http.StatusPreconditionFailed || status == http.StatusTooManyRequests:
		// Official google-colab-cli treats 412 as TooManyAssignmentsError / temporary capacity limit.
		return ErrCategoryCapacity
	case status == http.StatusBadRequest:
		if requestingAccelerator {
			return ErrCategoryQuotaOrEntitlement
		}
		return ErrCategoryUnknown
	case status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout:
		return ErrCategoryCapacity
	default:
		if status >= 500 {
			return ErrCategoryTransient
		}
		return ErrCategoryUnknown
	}
}

func (c *Client) doJSON(
	ctx context.Context,
	method string,
	rawURL string,
	extraHeaders map[string]string,
	requestingAccelerator bool,
	dest any,
) error {
	// Retry once on HTTP 401 after forcing an OAuth access-token refresh.
	for attempt := 0; attempt < 2; attempt++ {
		accessToken, err := c.auth.AccessToken(ctx, attempt == 1)
		if err != nil {
			return err
		}

		req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+accessToken)
		req.Header.Set("Accept", "application/json")
		req.Header.Set(headerClientAgent, colabClientAgent)
		for k, v := range extraHeaders {
			req.Header.Set(k, v)
		}

		resp, err := c.httpClient().Do(req)
		if err != nil {
			return &APIError{
				Endpoint:   rawURL,
				StatusCode: 0,
				Category:   ErrCategoryTransient,
				Message:    err.Error(),
			}
		}
		bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()

		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			raw := stripXSSI(string(bodyBytes))
			cat := classifyHTTPStatus(resp.StatusCode, raw, requestingAccelerator)
			return &APIError{
				Endpoint:   rawURL,
				StatusCode: resp.StatusCode,
				Category:   cat,
				Message:    extractColabErrorMessage(resp.StatusCode, raw, cat),
				RawBody:    truncateText(raw, 500),
			}
		}

		if dest == nil {
			return nil
		}
		cleaned := stripXSSI(string(bodyBytes))
		if cleaned == "" {
			return nil
		}
		if err := json.Unmarshal([]byte(cleaned), dest); err != nil {
			return fmt.Errorf("decode colab response from %s: %w", rawURL, err)
		}
		return nil
	}
	return ErrUnauthorized
}

func cleanErrorRawSnippet(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	if strings.Contains(lower, "<!doctype html") || strings.Contains(lower, "<html") {
		if start := strings.Index(lower, "<title>"); start >= 0 {
			rest := trimmed[start+len("<title>"):]
			restLower := lower[start+len("<title>"):]
			if end := strings.Index(restLower, "</title>"); end >= 0 {
				if title := strings.TrimSpace(rest[:end]); title != "" {
					return truncateText(title, 120)
				}
			}
		}
		return ""
	}
	flat := strings.Join(strings.Fields(trimmed), " ")
	return truncateText(flat, 180)
}

func extractColabErrorMessage(status int, raw string, cat ErrorCategory) string {
	var parsed map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err == nil {
		if errObj, ok := parsed["error"].(map[string]any); ok {
			if msg, ok := errObj["message"].(string); ok && strings.TrimSpace(msg) != "" {
				return strings.TrimSpace(msg)
			}
		}
		if msg, ok := parsed["message"].(string); ok && strings.TrimSpace(msg) != "" {
			return strings.TrimSpace(msg)
		}
	}
	rawSnippet := cleanErrorRawSnippet(raw)
	switch cat {
	case ErrCategoryCapacity:
		if rawSnippet != "" {
			return fmt.Sprintf("目标 GPU 池满或临时限流（HTTP %d：%s）", status, rawSnippet)
		}
		return fmt.Sprintf("目标 GPU 卡池暂时满载、并发实例已达上限或处于临时限流冷却期（HTTP %d）", status)
	case ErrCategoryQuotaOrEntitlement:
		if rawSnippet != "" {
			return fmt.Sprintf("Colab 拒绝分配请求（HTTP %d：%s）", status, rawSnippet)
		}
		return fmt.Sprintf("Colab 拒绝分配请求，可能无该卡型/规格权限或参数不匹配（HTTP %d）", status)
	case ErrCategoryAuth:
		if rawSnippet != "" {
			return fmt.Sprintf("Google Colab 授权已失效或权限不足（HTTP %d：%s）", status, rawSnippet)
		}
		return "Google Colab 授权已失效或权限不足，请重新绑定账号"
	default:
		if rawSnippet != "" {
			return fmt.Sprintf("HTTP %d: %s", status, rawSnippet)
		}
		return fmt.Sprintf("HTTP %d", status)
	}
}

type tunnelCcuInfoResponse struct {
	CurrentBalance        float64  `json:"currentBalance"`
	ConsumptionRateHourly float64  `json:"consumptionRateHourly"`
	AssignmentsCount      int      `json:"assignmentsCount"`
	EligibleGPUs          []string `json:"eligibleGpus"`
	IneligibleGPUs        []string `json:"ineligibleGpus"`
}

type paUserInfoResponse struct {
	SubscriptionTier        string   `json:"subscriptionTier"`
	PaidComputeUnitsBalance float64  `json:"paidComputeUnitsBalance"`
	ConsumptionRateHourly   float64  `json:"consumptionRateHourly"`
	AssignmentsCount        int      `json:"assignmentsCount"`
	EligibleGPUs            []string `json:"eligibleGpus"`
	IneligibleGPUs          []string `json:"ineligibleGpus"`
}

// GetQuota queries GET /tun/m/ccu-info and best-effort enriches subscription tier / eligible GPUs
// via GET /v1/user-info when accessible.
func (c *Client) GetQuota(ctx context.Context) (*QuotaInfo, bool, error) {
	var ccu tunnelCcuInfoResponse
	ccuURL := c.domain + "/tun/m/ccu-info?authuser=0"
	if err := c.doJSON(ctx, http.MethodGet, ccuURL, nil, false, &ccu); err != nil {
		return nil, false, err
	}

	info := &QuotaInfo{
		CurrentBalance:        ccu.CurrentBalance,
		ConsumptionRateHourly: ccu.ConsumptionRateHourly,
		AssignmentsCount:      ccu.AssignmentsCount,
		EligibleGPUs:          ccu.EligibleGPUs,
		IneligibleGPUs:        ccu.IneligibleGPUs,
		FetchedAt:             time.Now().UTC().Format(time.RFC3339),
		Source:                "tun/m/ccu-info",
	}

	paOK := false
	var pa paUserInfoResponse
	if paErr := c.doJSON(ctx, http.MethodGet, c.paAPI+"/v1/user-info", nil, false, &pa); paErr == nil {
		paOK = true
		if strings.TrimSpace(pa.SubscriptionTier) != "" {
			info.SubscriptionTier = strings.TrimSpace(pa.SubscriptionTier)
		}
		if len(pa.EligibleGPUs) > 0 {
			info.EligibleGPUs = pa.EligibleGPUs
		}
		if len(pa.IneligibleGPUs) > 0 {
			info.IneligibleGPUs = pa.IneligibleGPUs
		}
		if info.CurrentBalance == 0 && pa.PaidComputeUnitsBalance > 0 {
			info.CurrentBalance = pa.PaidComputeUnitsBalance
		}
		if info.ConsumptionRateHourly == 0 && pa.ConsumptionRateHourly > 0 {
			info.ConsumptionRateHourly = pa.ConsumptionRateHourly
		}
	}

	if info.ConsumptionRateHourly > 0 && info.CurrentBalance > 0 {
		info.EstimatedHoursLeft = info.CurrentBalance / info.ConsumptionRateHourly
	}
	return info, paOK, nil
}

type tunnelListedAssignment struct {
	Accelerator      string           `json:"accelerator"`
	Endpoint         string           `json:"endpoint"`
	Variant          any              `json:"variant"`
	MachineShape     any              `json:"machineShape"`
	RuntimeProxyInfo RuntimeProxyInfo `json:"runtimeProxyInfo"`
}

type tunnelListedAssignmentsResp struct {
	Assignments []tunnelListedAssignment `json:"assignments"`
}

// ListAssignments fetches active Colab runtimes from GET /tun/m/assignments.
func (c *Client) ListAssignments(ctx context.Context) ([]RuntimeInstance, error) {
	var resp tunnelListedAssignmentsResp
	u := c.domain + "/tun/m/assignments?authuser=0"
	if err := c.doJSON(ctx, http.MethodGet, u, nil, false, &resp); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	out := make([]RuntimeInstance, 0, len(resp.Assignments))
	for _, a := range resp.Assignments {
		acc := normalizeAcceleratorCode(a.Accelerator)
		spec, _ := LookupAccelerator(acc)
		exp := ""
		if a.RuntimeProxyInfo.TokenExpiresInSecond > 0 {
			exp = now.Add(time.Duration(a.RuntimeProxyInfo.TokenExpiresInSecond) * time.Second).Format(time.RFC3339)
		}
		out = append(out, RuntimeInstance{
			Endpoint:        a.Endpoint,
			Accelerator:     acc,
			Variant:         normalizeVariant(a.Variant, spec.Variant),
			MachineShape:    normalizeShape(a.MachineShape),
			ProxyURL:        strings.TrimRight(a.RuntimeProxyInfo.URL, "/"),
			TokenExpiresAt:  exp,
			ColabWebURL:     colabWebBaseFormat,
			ApproxCUPerHour: spec.ApproxCUPerHour,
			proxyToken:      a.RuntimeProxyInfo.Token,
		})
	}
	return out, nil
}

// CheckPublicAPI performs a lightweight read-only check against /v1beta/runtimes.
func (c *Client) CheckPublicAPI(ctx context.Context) bool {
	var raw map[string]any
	err := c.doJSON(ctx, http.MethodGet, c.publicAPI+"/v1beta/runtimes", nil, false, &raw)
	return err == nil
}

// AssignRequest configures a new Colab runtime allocation.
type AssignRequest struct {
	Accelerator string
	HighMem     bool
}

type getAssignResp struct {
	Token            string           `json:"token"`
	Endpoint         string           `json:"endpoint"`
	Accelerator      string           `json:"accelerator"`
	Variant          any              `json:"variant"`
	RuntimeProxyInfo RuntimeProxyInfo `json:"runtimeProxyInfo"`
}

type postAssignResp struct {
	Accelerator      string           `json:"accelerator"`
	Endpoint         string           `json:"endpoint"`
	Variant          any              `json:"variant"`
	RuntimeProxyInfo RuntimeProxyInfo `json:"runtimeProxyInfo"`
}

// Assign executes Google Colab's two-step GET(xsrf) -> POST(assign) handshake.
// If High-RAM (`shape=hm`) is requested and Colab rejects with HTTP 400, Assign automatically
// retries once with the default shape (omitting `shape=hm`) because several GPUs (e.g. G4, H100, L4)
// only expose a single machine shape and reject explicit `shape=hm`.
func (c *Client) Assign(ctx context.Context, req AssignRequest) (*RuntimeInstance, error) {
	spec, ok := LookupAccelerator(req.Accelerator)
	if !ok {
		return nil, fmt.Errorf("%w: unsupported accelerator %q", ErrInvalid, req.Accelerator)
	}
	sendHighMem := req.HighMem && !spec.HighMemOnly
	rt, err := c.assignOnce(ctx, spec, sendHighMem)
	if err == nil {
		return rt, nil
	}
	var apiErr *APIError
	if sendHighMem && errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusBadRequest {
		return c.assignOnce(ctx, spec, false)
	}
	return nil, err
}

func (c *Client) assignOnce(ctx context.Context, spec AcceleratorSpec, sendHighMem bool) (*RuntimeInstance, error) {
	nbh := newNotebookHash()
	params := url.Values{}
	params.Set("nbh", nbh)
	params.Set("authuser", "0")
	params.Set("variant", spec.Variant)
	if spec.ID != "NONE" {
		params.Set("accelerator", spec.ID)
	}
	if sendHighMem {
		params.Set("shape", "hm")
	}
	assignURL := c.domain + "/tun/m/assign?" + params.Encode()
	requestingAcc := spec.ID != "NONE"

	// Step 1: GET /tun/m/assign to acquire XSRF token (or receive an already-assigned runtime).
	var step1 getAssignResp
	if err := c.doJSON(ctx, http.MethodGet, assignURL, nil, requestingAcc, &step1); err != nil {
		return nil, err
	}
	if strings.TrimSpace(step1.Endpoint) != "" && strings.TrimSpace(step1.RuntimeProxyInfo.URL) != "" {
		return buildAssignedRuntime(step1.Endpoint, spec, sendHighMem, step1.RuntimeProxyInfo), nil
	}
	if strings.TrimSpace(step1.Token) == "" {
		return nil, &APIError{
			Endpoint:   assignURL,
			StatusCode: http.StatusPreconditionFailed,
			Category:   ErrCategoryCapacity,
			Message:    "Colab 未返回有效的分配握手令牌，可能当前资源池受限",
		}
	}

	// Step 2: POST /tun/m/assign with X-Goog-Colab-Token.
	var step2 postAssignResp
	err := c.doJSON(ctx, http.MethodPost, assignURL, map[string]string{
		headerXSRFToken: step1.Token,
	}, requestingAcc, &step2)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(step2.Endpoint) == "" || strings.TrimSpace(step2.RuntimeProxyInfo.URL) == "" {
		return nil, &APIError{
			Endpoint:   assignURL,
			StatusCode: http.StatusServiceUnavailable,
			Category:   ErrCategoryCapacity,
			Message:    "Colab 分配响应缺少 runtimeProxyInfo",
		}
	}

	assignedSpec := spec
	if resolved, ok := LookupAccelerator(step2.Accelerator); ok {
		assignedSpec = resolved
	}
	return buildAssignedRuntime(step2.Endpoint, assignedSpec, sendHighMem, step2.RuntimeProxyInfo), nil
}

func buildAssignedRuntime(endpoint string, spec AcceleratorSpec, highMem bool, rpi RuntimeProxyInfo) *RuntimeInstance {
	now := time.Now().UTC()
	exp := ""
	if rpi.TokenExpiresInSecond > 0 {
		exp = now.Add(time.Duration(rpi.TokenExpiresInSecond) * time.Second).Format(time.RFC3339)
	}
	shape := "Standard"
	if highMem || spec.HighMemOnly {
		shape = "High-RAM"
	}
	return &RuntimeInstance{
		Endpoint:        endpoint,
		Accelerator:     spec.ID,
		Variant:         spec.Variant,
		MachineShape:    shape,
		ProxyURL:        strings.TrimRight(rpi.URL, "/"),
		TokenExpiresAt:  exp,
		ColabWebURL:     colabWebBaseFormat,
		ApproxCUPerHour: spec.ApproxCUPerHour,
		CreatedAt:       now.Format(time.RFC3339),
		LastActiveAt:    now.Format(time.RFC3339),
		proxyToken:      rpi.Token,
	}
}

// Unassign releases a Colab runtime via the two-step GET(xsrf) -> POST(unassign) handshake.
func (c *Client) Unassign(ctx context.Context, endpoint string) error {
	clean := strings.TrimSpace(endpoint)
	if clean == "" {
		return fmt.Errorf("%w: endpoint is required", ErrInvalid)
	}
	u := c.domain + "/tun/m/unassign/" + url.PathEscape(clean) + "?authuser=0"
	var step1 struct {
		Token string `json:"token"`
	}
	if err := c.doJSON(ctx, http.MethodGet, u, nil, false, &step1); err != nil {
		return err
	}
	if strings.TrimSpace(step1.Token) == "" {
		return fmt.Errorf("missing xsrf token for unassign %s", clean)
	}
	return c.doJSON(ctx, http.MethodPost, u, map[string]string{
		headerXSRFToken: step1.Token,
	}, false, nil)
}

// KeepAlive pings the Colab Tunnel Frontend keep-alive endpoint for an active runtime.
// Matches official colab-vscode (/tun/m/<ep>/keep-alive/ with X-Colab-Tunnel: Google),
// falling back to ?authuser=0 if needed.
func (c *Client) KeepAlive(ctx context.Context, endpoint string) error {
	clean := strings.TrimSpace(endpoint)
	if clean == "" {
		return fmt.Errorf("%w: endpoint is required", ErrInvalid)
	}
	headers := map[string]string{
		headerColabTunnel: colabTunnelValue,
	}
	primary := c.domain + "/tun/m/" + url.PathEscape(clean) + "/keep-alive/"
	err := c.doJSON(ctx, http.MethodGet, primary, headers, false, nil)
	if err == nil {
		return nil
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) && (apiErr.StatusCode == http.StatusBadRequest || apiErr.StatusCode == http.StatusNotFound) {
		fallback := primary + "?authuser=0"
		if fbErr := c.doJSON(ctx, http.MethodGet, fallback, headers, false, nil); fbErr == nil {
			return nil
		}
	}
	return err
}

// DrivePropagationResult holds the outcome of a Google Drive credentials-propagation dry-run.
type DrivePropagationResult struct {
	XSRFToken               string
	Authorized              bool
	UnauthorizedRedirectURI string
	ErrorMessage            string
}

func (c *Client) drivePropagationURL(endpoint string, dryRun bool) string {
	params := url.Values{}
	params.Set("authuser", "0")
	params.Set("authtype", "dfs_ephemeral")
	params.Set("version", "2")
	if dryRun {
		params.Set("dryrun", "true")
	} else {
		params.Set("dryrun", "false")
	}
	params.Set("propagate", "true")
	params.Set("record", "false")
	return c.domain + "/tun/m/credentials-propagation/" + url.PathEscape(endpoint) + "?" + params.Encode()
}

func (c *Client) postDrivePropagation(ctx context.Context, rawURL, xsrfToken string, sendTunnelHeader bool, formBody bool) (int, map[string]any, string, error) {
	accessToken, err := c.auth.AccessToken(ctx, false)
	if err != nil {
		return 0, nil, "", err
	}

	var bodyReader io.Reader
	contentType := ""
	if formBody {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		_ = mw.WriteField("file_id", "empty.ipynb")
		_ = mw.Close()
		bodyReader = &body
		contentType = mw.FormDataContentType()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bodyReader)
	if err != nil {
		return 0, nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set(headerClientAgent, colabClientAgent)
	req.Header.Set(headerXSRFToken, xsrfToken)
	if sendTunnelHeader {
		req.Header.Set(headerColabTunnel, colabTunnelValue)
	}

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return 0, nil, "", err
	}
	defer resp.Body.Close()
	rawBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	rawText := string(rawBytes)
	parsed := parseLooseJSONObject(rawText)
	return resp.StatusCode, parsed, rawText, nil
}

func extractDrivePropagationDetail(data map[string]any, rawText string) string {
	if v, _ := data["error"].(string); strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	if v, _ := data["message"].(string); strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	stripped := stripXSSI(rawText)
	lower := strings.ToLower(stripped)
	if strings.Contains(lower, "<html") || strings.Contains(lower, "<!doctype html") {
		// Remove <style>...</style> and HTML tags to expose Google's actual <p> error detail.
		cleaned := stripped
		for {
			l := strings.ToLower(cleaned)
			s := strings.Index(l, "<style")
			if s < 0 {
				break
			}
			e := strings.Index(l[s:], "</style>")
			if e < 0 {
				break
			}
			cleaned = cleaned[:s] + " " + cleaned[s+e+len("</style>"):]
		}
		var out strings.Builder
		inTag := false
		for _, r := range cleaned {
			switch r {
			case '<':
				inTag = true
				out.WriteByte(' ')
			case '>':
				inTag = false
			default:
				if !inTag {
					out.WriteRune(r)
				}
			}
		}
		flat := strings.Join(strings.Fields(out.String()), " ")
		if flat != "" {
			return truncateText(flat, 320)
		}
	}
	return truncateText(stripped, 320)
}

func (c *Client) execDrivePropagationStep(ctx context.Context, stepURL string) (int, map[string]any, string, string, error) {
	type attemptMode struct {
		tunnelHeader bool
		formBody     bool
	}
	// Primary mode matches official google-colab-cli (record=false, empty POST body, X-Goog-Colab-Token).
	// Fallback modes cover Colab tunnel variants if primary returns HTTP 400.
	modes := []attemptMode{
		{tunnelHeader: false, formBody: false},
		{tunnelHeader: true, formBody: false},
		{tunnelHeader: false, formBody: true},
	}

	var lastStatus int
	var lastData map[string]any
	var lastRaw string
	var lastTok string
	for idx, mode := range modes {
		var step1 struct {
			Token string `json:"token"`
		}
		extra := map[string]string(nil)
		if mode.tunnelHeader {
			extra = map[string]string{headerColabTunnel: colabTunnelValue}
		}
		if err := c.doJSON(ctx, http.MethodGet, stepURL, extra, false, &step1); err != nil {
			if idx == 0 {
				return 0, nil, "", "", fmt.Errorf("drive propagation GET xsrf: %w", err)
			}
			break
		}
		if strings.TrimSpace(step1.Token) == "" {
			if idx == 0 {
				return 0, nil, "", "", errors.New("drive propagation GET did not return an XSRF token")
			}
			break
		}
		lastTok = step1.Token
		status, data, rawText, err := c.postDrivePropagation(ctx, stepURL, step1.Token, mode.tunnelHeader, mode.formBody)
		if err != nil {
			return 0, nil, "", lastTok, err
		}
		lastStatus, lastData, lastRaw = status, data, rawText
		if status != http.StatusBadRequest {
			return status, data, rawText, lastTok, nil
		}
		// If JSON payload already contains structured response (e.g. unauthorized_redirect_uri), stop retrying.
		if _, hasURI := data["unauthorized_redirect_uri"]; hasURI {
			return status, data, rawText, lastTok, nil
		}
	}
	return lastStatus, lastData, lastRaw, lastTok, nil
}

// StartDriveCredentialPropagation performs steps 1 & 2 of Colab's official dfs_ephemeral Drive mount
// protocol: GET XSRF token -> POST dryrun=true. If the Google account already consented to Drive
// propagation, Authorized is true and FinishDriveCredentialPropagation can run immediately with zero
// human interaction; otherwise UnauthorizedRedirectURI provides the one-time browser consent URL.
func (c *Client) StartDriveCredentialPropagation(ctx context.Context, endpoint string) (*DrivePropagationResult, error) {
	clean := strings.TrimSpace(endpoint)
	if clean == "" {
		return nil, fmt.Errorf("%w: endpoint is required", ErrInvalid)
	}
	dryURL := c.drivePropagationURL(clean, true)

	status, data, rawText, tok, err := c.execDrivePropagationStep(ctx, dryURL)
	if err != nil {
		return nil, fmt.Errorf("drive propagation dryrun: %w", err)
	}
	res := &DrivePropagationResult{
		XSRFToken: tok,
	}
	if okVal, _ := data["success"].(bool); okVal {
		res.Authorized = true
		return res, nil
	}
	if uri, _ := data["unauthorized_redirect_uri"].(string); strings.TrimSpace(uri) != "" {
		res.UnauthorizedRedirectURI = strings.TrimSpace(uri)
		return res, nil
	}
	detail := extractDrivePropagationDetail(data, rawText)
	res.ErrorMessage = fmt.Sprintf("HTTP %d: %s", status, detail)
	return res, fmt.Errorf("drive credentials propagation rejected (%s)", res.ErrorMessage)
}

// FinishDriveCredentialPropagation performs step 3 (GET fresh XSRF -> POST dryrun=false) to push
// ephemeral Drive credentials into the remote Colab VM so `drive.mount('/content/drive')` completes cleanly.
func (c *Client) FinishDriveCredentialPropagation(ctx context.Context, endpoint, _ string) error {
	clean := strings.TrimSpace(endpoint)
	if clean == "" {
		return fmt.Errorf("%w: endpoint is required", ErrInvalid)
	}
	finalURL := c.drivePropagationURL(clean, false)
	status, data, rawText, _, err := c.execDrivePropagationStep(ctx, finalURL)
	if err != nil {
		return fmt.Errorf("drive propagation finalize: %w", err)
	}
	if status < 200 || status >= 300 {
		detail := extractDrivePropagationDetail(data, rawText)
		return fmt.Errorf("drive propagation finalize HTTP %d: %s", status, detail)
	}
	if okVal, hasOK := data["success"].(bool); hasOK && !okVal {
		if uri, _ := data["unauthorized_redirect_uri"].(string); strings.TrimSpace(uri) != "" {
			return fmt.Errorf("drive propagation still requires browser consent: %s", strings.TrimSpace(uri))
		}
		detail := extractDrivePropagationDetail(data, rawText)
		return fmt.Errorf("drive propagation finalize rejected: %s", detail)
	}
	return nil
}

func parseLooseJSONObject(raw string) map[string]any {
	candidates := []string{strings.TrimSpace(raw), stripXSSI(raw)}
	if idx := strings.IndexByte(raw, '\n'); idx >= 0 {
		candidates = append(candidates, strings.TrimSpace(raw[idx+1:]))
	}
	if idx := strings.LastIndexByte(raw, '\n'); idx >= 0 {
		candidates = append(candidates, strings.TrimSpace(raw[idx+1:]))
	}
	for _, cand := range candidates {
		if cand == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(cand), &m); err == nil && m != nil {
			return m
		}
	}
	return map[string]any{}
}

// newNotebookHash replicates google-colab-cli's uuid_to_web_safe_base64 (44-char padded UUID).
func newNotebookHash() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	raw := fmt.Sprintf("%08x_%04x_%04x_%04x_%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
	if len(raw) < 44 {
		raw += strings.Repeat(".", 44-len(raw))
	}
	return raw
}

func normalizeAcceleratorCode(raw string) string {
	upper := strings.ToUpper(strings.TrimSpace(raw))
	if upper == "" {
		return "NONE"
	}
	return upper
}

func normalizeVariant(raw any, fallback string) string {
	switch v := raw.(type) {
	case string:
		u := strings.ToUpper(strings.TrimSpace(v))
		if u != "" {
			return u
		}
	case float64:
		switch int(v) {
		case 1:
			return "GPU"
		case 2:
			return "TPU"
		default:
			return "DEFAULT"
		}
	}
	if fallback != "" {
		return fallback
	}
	return "DEFAULT"
}

func normalizeShape(raw any) string {
	switch v := raw.(type) {
	case string:
		u := strings.ToUpper(strings.TrimSpace(v))
		if u == "HIGH_RAM" || u == "SHAPE_HIGHMEM" || u == "HIGH-RAM" || u == "1" {
			return "High-RAM"
		}
	case float64:
		if int(v) == 1 {
			return "High-RAM"
		}
	}
	return "Standard"
}
