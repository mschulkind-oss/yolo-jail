package copilotauth

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
)

const maxTokenRequestBytes = 64 << 10

// StatusResponse is the JSON payload returned by GET /v1/status.
// It never contains github_token or copilot_token.
type StatusResponse struct {
	LoggedIn         bool   `json:"logged_in"`
	EnterpriseDomain string `json:"enterprise_domain"`
	APIBaseURL       string `json:"api_base_url"`
	CopilotExpiresAt int64  `json:"copilot_expires_at"`
	Generation       uint64 `json:"generation"`
}

type errorResponse struct {
	Error   string `json:"error"`
	Message string `json:"message"`
}

// NewAccessHandler returns the HTTP handler for access-only host daemon
// grants. It serves only /v1/token (which never returns github_token) and
// /v1/status (non-secret state).
func NewAccessHandler(broker Broker) http.Handler {
	return NewHandler(broker)
}

// NewHandler returns the HTTP handler for copilot-auth-broker's JSON-over-HTTP API.
func NewHandler(broker Broker) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/token", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse{
				Error:   "method_not_allowed",
				Message: "POST required",
			})
			return
		}
		var req TokenRequest
		body, err := io.ReadAll(io.LimitReader(r.Body, maxTokenRequestBytes+1))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{
				Error:   "invalid_request",
				Message: "failed to read request body",
			})
			return
		}
		if len(body) > maxTokenRequestBytes {
			writeJSON(w, http.StatusBadRequest, errorResponse{
				Error:   "invalid_request",
				Message: "request body too large",
			})
			return
		}
		if trimmed := strings.TrimSpace(string(body)); trimmed != "" {
			if err := json.Unmarshal([]byte(trimmed), &req); err != nil {
				writeJSON(w, http.StatusBadRequest, errorResponse{
					Error:   "invalid_request",
					Message: "invalid JSON request body",
				})
				return
			}
		}

		res, err := broker.Token(r.Context(), req)
		if err != nil {
			switch {
			case errors.Is(err, ErrLoginRequired):
				writeJSON(w, http.StatusUnauthorized, errorResponse{
					Error:   "login_required",
					Message: ErrLoginRequired.Error(),
				})
			case errors.Is(err, ErrLockTimeout):
				writeJSON(w, http.StatusServiceUnavailable, errorResponse{
					Error:   "lock_timeout",
					Message: err.Error(),
				})
			default:
				writeJSON(w, http.StatusBadGateway, errorResponse{
					Error:   "upstream_error",
					Message: err.Error(),
				})
			}
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("/v1/status", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse{
				Error:   "method_not_allowed",
				Message: "GET required",
			})
			return
		}
		state, err := broker.Current()
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				writeJSON(w, http.StatusOK, StatusResponse{LoggedIn: false})
				return
			}
			writeJSON(w, http.StatusInternalServerError, errorResponse{
				Error:   "state_error",
				Message: "Copilot credential state is unreadable",
			})
			return
		}
		writeJSON(w, http.StatusOK, StatusResponse{
			LoggedIn:         true,
			EnterpriseDomain: state.EnterpriseDomain,
			APIBaseURL:       state.APIBaseURL,
			CopilotExpiresAt: state.CopilotExpiresAt,
			Generation:       state.Generation,
		})
	})

	return mux
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
