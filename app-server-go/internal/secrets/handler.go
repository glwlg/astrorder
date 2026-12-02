package secrets

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
)

const maxManageBodySize = 1 << 20 // 1 MiB

// Matches reports whether method + reqPath belong to the Secrets REST API or local Secret Gateway.
func Matches(method, reqPath string) bool {
	if strings.HasPrefix(reqPath, GatewayPrefix) {
		return true
	}
	clean := strings.TrimRight(reqPath, "/")
	if clean == BasePath {
		return method == http.MethodGet || method == http.MethodPost
	}
	if !strings.HasPrefix(clean, BasePath+"/") {
		return false
	}
	rest := strings.TrimPrefix(clean, BasePath+"/")
	parts := strings.Split(rest, "/")
	switch len(parts) {
	case 1:
		switch parts[0] {
		case "audit":
			return method == http.MethodGet
		default:
			return method == http.MethodGet || method == http.MethodPatch || method == http.MethodDelete
		}
	case 2:
		if parts[1] == "test" && method == http.MethodPost {
			return true
		}
	}
	return false
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Ephemeral grant-authenticated local reverse proxy gateway (used by official SDKs).
	if strings.HasPrefix(r.URL.Path, GatewayPrefix) {
		s.ServeGatewayHTTP(w, r)
		return
	}

	if s.options.Authorizer == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "Authentication is not configured")
		return
	}
	if failure := s.options.Authorizer.AuthorizeBrowser(r); failure != nil {
		writeJSONError(w, failure.Status, failure.Detail)
		return
	}

	clean := strings.TrimRight(r.URL.Path, "/")
	if clean == BasePath {
		switch r.Method {
		case http.MethodGet:
			s.handleList(w, r)
		case http.MethodPost:
			s.handleCreate(w, r)
		default:
			writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
		}
		return
	}

	rest := strings.TrimPrefix(clean, BasePath+"/")
	parts := strings.Split(rest, "/")
	if len(parts) == 1 {
		switch parts[0] {
		case "audit":
			limit := 50
			if raw := r.URL.Query().Get("limit"); raw != "" {
				if n, err := strconv.Atoi(raw); err == nil && n > 0 {
					limit = n
				}
			}
			secretID := strings.TrimSpace(r.URL.Query().Get("secret_id"))
			items := s.vault.ListAudit(limit, secretID)
			writeJSON(w, http.StatusOK, map[string]any{"items": items})
			return
		default:
			id := parts[0]
			switch r.Method {
			case http.MethodGet:
				view, err := s.GetView(r.Context(), id)
				if err != nil {
					writeServiceError(w, err)
					return
				}
				writeJSON(w, http.StatusOK, view)
			case http.MethodPatch:
				s.handleUpdate(w, r, id)
			case http.MethodDelete:
				removed, err := s.vault.Delete(id)
				if err != nil {
					writeServiceError(w, err)
					return
				}
				s.InvalidateSecretCache(removed.ID)
				writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": removed})
			default:
				writeJSONError(w, http.StatusMethodNotAllowed, "Method Not Allowed")
			}
			return
		}
	}

	if len(parts) == 2 && parts[1] == "test" && r.Method == http.MethodPost {
		res, err := s.TestSecret(r.Context(), parts[0])
		if err != nil {
			writeServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
		return
	}

	writeJSONError(w, http.StatusNotFound, "Not Found")
}

func (s *Service) handleList(w http.ResponseWriter, r *http.Request) {
	items, err := s.ListViews(r.Context())
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":     items,
		"providers": s.ListEnabledProviders(r.Context()),
	})
}

func (s *Service) handleCreate(w http.ResponseWriter, r *http.Request) {
	var req CreateSecretRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := s.vault.Create(req)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	view, err := s.GetView(r.Context(), created.ID)
	if err != nil {
		writeJSON(w, http.StatusCreated, created)
		return
	}
	writeJSON(w, http.StatusCreated, view)
}

func (s *Service) handleUpdate(w http.ResponseWriter, r *http.Request, id string) {
	var req UpdateSecretRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := s.vault.Update(id, req)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	s.InvalidateSecretCache(updated.ID)
	view, err := s.GetView(r.Context(), updated.ID)
	if err != nil {
		writeJSON(w, http.StatusOK, updated)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func decodeJSONBody(r *http.Request, dst any) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxManageBodySize+1))
	if err != nil {
		return errors.New("读取请求体失败")
	}
	if len(raw) > maxManageBodySize {
		return errors.New("请求体过大")
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return errors.New("JSON 格式无效: " + err.Error())
	}
	return nil
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		writeJSONError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrInvalid):
		writeJSONError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrConflict):
		writeJSONError(w, http.StatusConflict, err.Error())
	case errors.Is(err, ErrForbidden):
		writeJSONError(w, http.StatusForbidden, err.Error())
	default:
		writeJSONError(w, http.StatusInternalServerError, err.Error())
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeJSONError(w http.ResponseWriter, status int, detail string) {
	writeJSON(w, status, map[string]any{"detail": detail})
}
