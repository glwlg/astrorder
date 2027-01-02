package concierge

import (
	"encoding/json"
	"net/http"
	"strings"
)

// Matches reports whether an HTTP request targets the Concierge API.
func Matches(method, path string) bool {
	clean := strings.TrimRight(path, "/")
	switch clean {
	case BasePath + "/state", BasePath + "/targets", BasePath + "/mobile/state":
		return method == http.MethodGet
	case BasePath + "/settings", BasePath + "/agents-md":
		return method == http.MethodGet || method == http.MethodPut || method == http.MethodPatch
	case BasePath + "/utterance",
		BasePath + "/session/new",
		BasePath + "/avatar/display",
		BasePath + "/decisions/resolve",
		BasePath + "/briefings/dismiss",
		BasePath + "/jobs/clear",
		BasePath + "/mobile/listening":
		return method == http.MethodPost
	default:
		return false
	}
}

// Handler exposes HTTP endpoints for the Noosphere Concierge & Desktop Avatar.
type Handler struct {
	svc *Service
}

// NewHandler creates an HTTP handler backed by a Concierge Service.
func NewHandler(opts Options) *Handler {
	return &Handler{svc: NewService(opts)}
}

// Service returns the underlying Concierge Service for in-process hooks (BLE remote, SessionWatch).
func (h *Handler) Service() *Service {
	if h == nil {
		return nil
	}
	return h.svc
}

// ServeHTTP dispatches /api/v1/concierge/* requests.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.svc == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Concierge service is not configured")
		return
	}
	if h.svc.authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := h.svc.authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}

	clean := strings.TrimRight(r.URL.Path, "/")
	switch clean {
	case BasePath + "/state":
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w, http.MethodGet)
			return
		}
		writeJSON(w, http.StatusOK, h.svc.Snapshot(r.Context()))

	case BasePath + "/mobile/state":
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w, http.MethodGet)
			return
		}
		writeJSON(w, http.StatusOK, h.svc.MobileSnapshot(r.Context(), r.URL.Query().Get("realm_id")))

	case BasePath + "/mobile/listening":
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, http.MethodPost)
			return
		}
		var req MobileListeningRequest
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req)
		state := h.svc.SetMobileListeningState(r.Context(), req)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": state})

	case BasePath + "/targets":
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w, http.MethodGet)
			return
		}
		writeJSON(w, http.StatusOK, h.svc.ListTargets(r.Context()))

	case BasePath + "/agents-md":
		switch r.Method {
		case http.MethodGet:
			res, err := h.svc.GetAgentsMD(r.Context())
			if err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, res)
		case http.MethodPut, http.MethodPatch:
			var req SaveAgentsMDRequest
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAgentsMDBytes)).Decode(&req); err != nil {
				writeJSONError(w, http.StatusBadRequest, "Invalid AGENTS.md payload")
				return
			}
			res, err := h.svc.SaveAgentsMD(r.Context(), req)
			if err != nil {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, res)
		default:
			writeMethodNotAllowed(w, "GET, PUT, PATCH")
		}

	case BasePath + "/session/new":
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, http.MethodPost)
			return
		}
		var req NewSessionRequest
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req)
		voiceMode := req.VoiceMode || isVoiceAutoRouteSource(req.Source)
		res, err := h.svc.newStewardSessionForRealm(r.Context(), req.RealmID, req.Prompt, req.Source, req.ResetAll, voiceMode)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, res)

	case BasePath + "/settings":
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, h.svc.GetSettings(r.Context()))
		case http.MethodPut, http.MethodPatch:
			var patch SettingsPatch
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&patch); err != nil {
				writeJSONError(w, http.StatusBadRequest, "Invalid settings payload")
				return
			}
			updated := h.svc.UpdateSettings(r.Context(), patch)
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":       true,
				"settings": updated,
				"state":    h.svc.Snapshot(r.Context()),
			})
		default:
			writeMethodNotAllowed(w, "GET, PUT, PATCH")
		}

	case BasePath + "/utterance":
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, http.MethodPost)
			return
		}
		var req UtteranceRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "Invalid utterance payload")
			return
		}
		res, err := h.svc.HandleUtterance(r.Context(), req)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, res)

	case BasePath + "/avatar/display":
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, http.MethodPost)
			return
		}
		var req AvatarDisplayRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "Invalid avatar display payload")
			return
		}
		if strings.TrimSpace(req.Source) == "" {
			req.Source = "user"
		}
		res, err := h.svc.SetAvatarDisplayMode(r.Context(), req)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"display": res,
			"state":   h.svc.Snapshot(r.Context()),
		})

	case BasePath + "/decisions/resolve":
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, http.MethodPost)
			return
		}
		var req DecisionResolveRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
			writeJSONError(w, http.StatusBadRequest, "Invalid decision payload")
			return
		}
		res, err := h.svc.ResolveDecision(r.Context(), req)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, res)

	case BasePath + "/briefings/dismiss":
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, http.MethodPost)
			return
		}
		var body struct {
			ID string `json:"id"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 8*1024)).Decode(&body)
		state := h.svc.DismissBriefing(r.Context(), body.ID)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": state})

	case BasePath + "/jobs/clear":
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, http.MethodPost)
			return
		}
		state := h.svc.ClearCompletedJobs(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": state})

	default:
		writeJSONError(w, http.StatusNotFound, "Not Found")
	}
}

func writeMethodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeJSONError(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, map[string]string{"detail": detail})
}
