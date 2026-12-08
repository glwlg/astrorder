package settingsapi

import (
	"net/http"

	"astrorder.dev/app-server/internal/store"
)

const officeGovernancePath = "/api/v1/office/governance"

func (h *handler) getOfficeGovernance(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if h.Store == nil {
		writeJSON(w, http.StatusOK, store.DefaultProjectGovernanceConfig())
		return
	}
	cfg, err := h.Store.ReadProjectGovernance(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, "读取项目治理与脱敏护栏配置失败")
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (h *handler) setOfficeGovernance(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if h.Store == nil {
		fail(w, http.StatusInternalServerError, "Preference storage is unavailable")
		return
	}
	var req store.ProjectGovernanceConfig
	if err := decode(r, &req); err != nil {
		fail(w, http.StatusUnprocessableEntity, "Invalid request")
		return
	}
	if req.SensitivityRules == nil {
		req.SensitivityRules = []string{}
	}
	saved, err := h.Store.SaveProjectGovernance(r.Context(), req)
	if err != nil {
		fail(w, http.StatusInternalServerError, "保存项目治理与脱敏护栏配置失败")
		return
	}
	writeJSON(w, http.StatusOK, saved)
}
