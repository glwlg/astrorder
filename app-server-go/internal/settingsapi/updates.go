package settingsapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"astrorder.dev/app-server/internal/updater"
)

const updatesPrefix = "/api/v1/services/updates/"

func matchesUpdates(method, path string) bool {
	switch path {
	case updatesPrefix + "status":
		return method == http.MethodGet
	case updatesPrefix + "check", updatesPrefix + "download", updatesPrefix + "apply":
		return method == http.MethodPost
	case updatesPrefix + "config":
		return method == http.MethodPut || method == http.MethodPost
	default:
		return false
	}
}

func (h *handler) updates(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !matchesUpdates(r.Method, r.URL.Path) {
		fail(w, http.StatusNotFound, "在线更新接口不存在")
		return
	}
	if h.Authorizer == nil {
		fail(w, http.StatusServiceUnavailable, "在线更新认证不可用")
		return
	}
	if r.URL.Query().Has("token") {
		fail(w, http.StatusUnauthorized, "请先登录星序")
		return
	}
	if r.Method != http.MethodGet && r.Header.Get("Origin") == "" {
		fail(w, http.StatusForbidden, "必须提供请求来源")
		return
	}
	if e := h.Authorizer.AuthorizeBrowser(r); e != nil {
		fail(w, e.Status, e.Detail)
		return
	}
	if h.Updater == nil {
		fail(w, http.StatusServiceUnavailable, updater.ErrUnavailable.Error())
		return
	}

	switch r.URL.Path {
	case updatesPrefix + "status":
		writeJSON(w, http.StatusOK, h.Updater.Status(r.Context()))
		return
	case updatesPrefix + "check":
		status, err := h.Updater.Check(r.Context())
		if err != nil {
			code := http.StatusBadGateway
			if errors.Is(err, updater.ErrBusy) {
				code = http.StatusConflict
			}
			writeJSON(w, code, map[string]any{"detail": err.Error(), "status": status})
			return
		}
		writeJSON(w, http.StatusOK, status)
		return
	case updatesPrefix + "download":
		status, err := h.Updater.StartDownload(r.Context())
		if err != nil {
			code := http.StatusBadRequest
			if errors.Is(err, updater.ErrBusy) {
				code = http.StatusConflict
			} else if errors.Is(err, updater.ErrUnavailable) {
				code = http.StatusServiceUnavailable
			}
			writeJSON(w, code, map[string]any{"detail": err.Error(), "status": status})
			return
		}
		writeJSON(w, http.StatusAccepted, status)
		return
	case updatesPrefix + "apply":
		var payload struct {
			Confirm    bool `json:"confirm"`
			DesktopPID int  `json:"desktop_pid,omitempty"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err != nil || !payload.Confirm {
			fail(w, http.StatusUnprocessableEntity, "必须明确确认安装更新")
			return
		}
		var extra any
		if decoder.Decode(&extra) != io.EOF {
			fail(w, http.StatusUnprocessableEntity, "更新请求格式无效")
			return
		}
		status, err := h.Updater.Apply(r.Context(), payload.DesktopPID)
		if err != nil {
			code := http.StatusBadRequest
			if errors.Is(err, updater.ErrBusy) {
				code = http.StatusConflict
			} else if errors.Is(err, updater.ErrUnavailable) {
				code = http.StatusServiceUnavailable
			}
			writeJSON(w, code, map[string]any{"detail": err.Error(), "status": status})
			return
		}
		writeJSON(w, http.StatusAccepted, status)
		return
	case updatesPrefix + "config":
		var payload updater.Config
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&payload); err != nil {
			fail(w, http.StatusUnprocessableEntity, "更新配置格式无效")
			return
		}
		var extra any
		if decoder.Decode(&extra) != io.EOF {
			fail(w, http.StatusUnprocessableEntity, "更新配置包含多余内容")
			return
		}
		if _, err := h.Updater.SaveConfig(r.Context(), payload); err != nil {
			fail(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, h.Updater.Status(r.Context()))
		return
	}
}
