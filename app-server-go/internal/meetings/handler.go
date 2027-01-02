package meetings

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"astrorder.dev/app-server/internal/auth"
	"astrorder.dev/app-server/internal/decision"
	"astrorder.dev/app-server/internal/settingsapi"
	"astrorder.dev/app-server/internal/store"
)

const (
	BasePath        = "/api/v1/meetings"
	maxJSONReqBytes = 8 << 20
)

type BrowserAuthorizer interface {
	AuthorizeBrowser(*http.Request) *auth.Error
}

// EventPublisher publishes meeting completion events into Astrorder's EventHub.
type EventPublisher interface {
	Publish(ctx context.Context, eventType string, data map[string]any) error
}

type Options struct {
	Store         *store.Store
	Authorizer    BrowserAuthorizer
	HTTPClient    *http.Client
	EventPub      EventPublisher
	SessionSubmit func(ctx context.Context, payload map[string]any) (map[string]any, error)
	MindCapsule   func(ctx context.Context, projectKey, title string) string
	Logger        *slog.Logger
}

type handler struct {
	store         *store.Store
	authorizer    BrowserAuthorizer
	httpClient    *http.Client
	eventPub      EventPublisher
	sessionSubmit func(ctx context.Context, payload map[string]any) (map[string]any, error)
	mindCapsule   func(ctx context.Context, projectKey, title string) string
	logger        *slog.Logger
	mu            sync.Mutex
}

func NewHandler(options Options) http.Handler {
	client := options.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	logger := options.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &handler{
		store:         options.Store,
		authorizer:    options.Authorizer,
		httpClient:    client,
		eventPub:      options.EventPub,
		sessionSubmit: options.SessionSubmit,
		mindCapsule:   options.MindCapsule,
		logger:        logger,
	}
}

// SetSessionSubmitter binds the command submitter used for silent calibration pushes.
func (h *handler) SetSessionSubmitter(fn func(ctx context.Context, payload map[string]any) (map[string]any, error)) {
	h.mu.Lock()
	h.sessionSubmit = fn
	h.mu.Unlock()
}

func (h *handler) getSessionSubmitter() func(ctx context.Context, payload map[string]any) (map[string]any, error) {
	h.mu.Lock()
	fn := h.sessionSubmit
	h.mu.Unlock()
	return fn
}

// Matches reports whether this package owns the requested method and path.
func Matches(method, reqPath string) bool {
	switch reqPath {
	case BasePath:
		return method == http.MethodGet || method == http.MethodPost || method == http.MethodDelete
	case BasePath + "/summarize":
		return method == http.MethodPost
	case BasePath + "/triage":
		return method == http.MethodPost
	case BasePath + "/action-items":
		return method == http.MethodGet || method == http.MethodPatch || method == http.MethodDelete
	case BasePath + "/action-items/feedback":
		return method == http.MethodPost
	case BasePath + "/settings":
		return method == http.MethodGet || method == http.MethodPut
	case BasePath + "/settings/test":
		return method == http.MethodPost
	default:
		return false
	}
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := h.authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}

	switch r.URL.Path {
	case BasePath:
		switch r.Method {
		case http.MethodGet:
			h.handleListMeetings(w, r)
		case http.MethodPost:
			h.handleSaveMeeting(w, r)
		case http.MethodDelete:
			h.handleDeleteMeeting(w, r)
		default:
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		}
	case BasePath + "/summarize":
		h.handleSummarize(w, r)
	case BasePath + "/triage":
		h.handleTriage(w, r)
	case BasePath + "/action-items":
		switch r.Method {
		case http.MethodGet:
			h.handleListActionItems(w, r)
		case http.MethodPatch:
			h.handlePatchActionItem(w, r)
		case http.MethodDelete:
			h.handleDeleteActionItem(w, r)
		default:
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		}
	case BasePath + "/action-items/feedback":
		h.handleFeedbackActionItem(w, r)
	case BasePath + "/settings":
		switch r.Method {
		case http.MethodGet:
			h.handleGetSettings(w, r)
		case http.MethodPut:
			h.handlePutSettings(w, r)
		default:
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		}
	case BasePath + "/settings/test":
		h.handleTestSettings(w, r)
	default:
		writeJSONError(w, http.StatusNotFound, "Not Found")
	}
}

func (h *handler) handleListMeetings(w http.ResponseWriter, r *http.Request) {
	items, err := h.loadMeetings(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "读取会议记录失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (h *handler) handleSaveMeeting(w http.ResponseWriter, r *http.Request) {
	var rec MeetingRecord
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONReqBytes)).Decode(&rec); err != nil {
		writeJSONError(w, http.StatusBadRequest, "无效的会议记录 JSON")
		return
	}
	saved, err := h.saveMeeting(r.Context(), rec)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (h *handler) handleDeleteMeeting(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if err := h.deleteMeeting(r.Context(), id); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

func upstreamStatusForError(err error) int {
	if err == nil {
		return http.StatusOK
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return http.StatusGatewayTimeout
	}
	msg := err.Error()
	if strings.Contains(msg, "请先开始实时录制") || strings.Contains(msg, "无效") || strings.Contains(msg, "缺少") {
		return http.StatusBadRequest
	}
	if strings.Contains(msg, "超时") || strings.Contains(strings.ToLower(msg), "deadline exceeded") {
		return http.StatusGatewayTimeout
	}
	if strings.Contains(msg, "模型") || strings.Contains(msg, "LLM") || strings.Contains(msg, "HTTP ") || strings.Contains(msg, "连接") || strings.Contains(msg, "上游") {
		return http.StatusBadGateway
	}
	return http.StatusBadRequest
}

func (h *handler) handleSummarize(w http.ResponseWriter, r *http.Request) {
	var req SummarizeRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONReqBytes)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "无效的会议总结请求 JSON")
		return
	}
	resp, err := h.Summarize(r.Context(), req)
	if err != nil {
		writeJSONError(w, upstreamStatusForError(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *handler) handleTriage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title               string `json:"title"`
		PreviousSummary     string `json:"previous_summary"`
		NewTranscript       string `json:"new_transcript"`
		ExistingActionCount int    `json:"existing_action_count"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONReqBytes)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "无效的会议分诊请求 JSON")
		return
	}
	verdict, err := decision.EvaluateMeetingActionGate(r.Context(), h.store, decision.MeetingGateRequest{
		Title:               req.Title,
		PreviousSummary:     req.PreviousSummary,
		NewTranscript:       req.NewTranscript,
		ExistingActionCount: req.ExistingActionCount,
		HTTPClient:          h.httpClient,
	})
	if err != nil {
		writeJSONError(w, upstreamStatusForError(err), err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"triage": verdict,
	})
}

func (h *handler) handleListActionItems(w http.ResponseWriter, r *http.Request) {
	statusFilter := strings.TrimSpace(r.URL.Query().Get("status"))
	items, openCount, err := h.listActionItems(r.Context(), statusFilter)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "读取会议行动项失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":      items,
		"open_count": openCount,
	})
}

func (h *handler) handlePatchActionItem(w http.ResponseWriter, r *http.Request) {
	var req ActionItemPatchRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "无效的行动项更新请求 JSON")
		return
	}
	updated, nextItem, err := h.patchActionItem(r.Context(), req)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if nextItem != nil {
		writeJSON(w, http.StatusOK, struct {
			MeetingActionItem
			NextItem *MeetingActionItem `json:"next_item,omitempty"`
		}{
			MeetingActionItem: updated,
			NextItem:          nextItem,
		})
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (h *handler) handleDeleteActionItem(w http.ResponseWriter, r *http.Request) {
	meetingID := strings.TrimSpace(r.URL.Query().Get("meeting_id"))
	itemID := strings.TrimSpace(r.URL.Query().Get("item_id"))
	if itemID == "" && r.Body != nil {
		var body struct {
			MeetingID string `json:"meeting_id"`
			ItemID    string `json:"item_id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err == nil {
			if meetingID == "" {
				meetingID = strings.TrimSpace(body.MeetingID)
			}
			itemID = strings.TrimSpace(body.ItemID)
		}
	}
	if err := h.deleteActionItem(r.Context(), meetingID, itemID); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item_id": itemID})
}

func (h *handler) handleFeedbackActionItem(w http.ResponseWriter, r *http.Request) {
	var req ActionItemFeedbackRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "无效的校准反馈请求 JSON")
		return
	}
	updated, fb, notified, notifyErr, err := h.feedbackActionItem(r.Context(), req)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, settingsapi.ErrTodoInvalidDecision) {
			status = http.StatusUnprocessableEntity
		}
		writeJSONError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"feedback":         fb,
		"item":             updated,
		"notified_session": notified,
		"notify_error":     notifyErr,
	})
}

func (h *handler) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := h.getPublicSettings(r.Context())
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "读取会议配置失败")
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

func (h *handler) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var req MeetingSettings
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "无效的配置 JSON")
		return
	}
	saved, err := h.saveSettings(r.Context(), req)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (h *handler) handleTestSettings(w http.ResponseWriter, r *http.Request) {
	var req *MeetingSettings
	if r.Body != nil {
		var body MeetingSettings
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err == nil {
			req = &body
		}
	}
	resp := h.TestSettingsConnectivity(r.Context(), req)
	writeJSON(w, http.StatusOK, resp)
}

func writeJSONError(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, map[string]string{"detail": detail})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
