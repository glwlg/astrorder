package settingsapi

import (
	"encoding/json"
	"net/http"
	"strings"
)

const (
	officeRoutingPath      = "/api/v1/office/routing"
	prefOfficeCommandCenter = "office:command_center"
)

// OfficeCommandCenterSettings mirrors websentinel.OfficeCommandCenterConfig stored
// under preference key "office:command_center".
type OfficeCommandCenterSettings struct {
	Enabled        bool   `json:"enabled"`
	SessionKey     string `json:"session_key"`
	Silent         bool   `json:"silent"`
	OAOnly         bool   `json:"oa_only"`
	PromptTemplate string `json:"prompt_template,omitempty"`
}

func defaultOfficeCommandCenterSettings() OfficeCommandCenterSettings {
	return OfficeCommandCenterSettings{
		Enabled: false,
		Silent:  true,
		OAOnly:  true,
	}
}

func (h *handler) getOfficeRouting(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cfg := defaultOfficeCommandCenterSettings()
	if h.Store != nil {
		pref, err := h.Store.GetPreference(r.Context(), prefOfficeCommandCenter)
		if err != nil {
			fail(w, http.StatusInternalServerError, "读取办公自动路由配置失败")
			return
		}
		if pref.Exists && pref.Value != nil {
			if raw, mErr := json.Marshal(pref.Value); mErr == nil {
				_ = json.Unmarshal(raw, &cfg)
			}
		}
	}
	cfg.SessionKey = strings.TrimSpace(cfg.SessionKey)
	writeJSON(w, http.StatusOK, cfg)
}

func (h *handler) setOfficeRouting(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if h.Store == nil {
		fail(w, http.StatusInternalServerError, "Preference storage is unavailable")
		return
	}
	var req OfficeCommandCenterSettings
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusUnprocessableEntity, "Invalid request")
		return
	}
	req.SessionKey = strings.TrimSpace(req.SessionKey)
	req.PromptTemplate = strings.TrimSpace(req.PromptTemplate)
	if req.SessionKey != "" {
		parts := strings.SplitN(req.SessionKey, "::", 2)
		if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
			fail(w, http.StatusUnprocessableEntity, "session_key 格式无效（需 agent_id::session_id）")
			return
		}
		req.SessionKey = strings.TrimSpace(parts[0]) + "::" + strings.TrimSpace(parts[1])
	}
	if err := h.Store.SetPreference(r.Context(), prefOfficeCommandCenter, req, true); err != nil {
		fail(w, http.StatusInternalServerError, "保存办公自动路由配置失败")
		return
	}
	writeJSON(w, http.StatusOK, req)
}
