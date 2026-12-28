package workspace

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"time"
)

//go:embed local_ui.html
var localUIHTML []byte

// NewLocalUIHandler returns an HTTP handler powering `castor ui` for a local workspace.
func (e *Engine) NewLocalUIHandler(wsDir, owner string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(localUIHTML)
	})
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, _ *http.Request) {
		rep, err := e.Status(wsDir)
		if err != nil {
			writeLocalJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeLocalJSON(w, http.StatusOK, rep)
	})
	mux.HandleFunc("POST /api/checkout", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Target   string `json:"target"`
			AllViews bool   `json:"all_views"`
			TTL      string `json:"ttl"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			writeLocalJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
			return
		}
		var ttl time.Duration
		if req.TTL != "" {
			parsed, err := time.ParseDuration(req.TTL)
			if err != nil {
				writeLocalJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid ttl: " + err.Error()})
				return
			}
			ttl = parsed
		}
		recs, err := e.Checkout(r.Context(), wsDir, req.Target, CheckoutOptions{
			AllViews: req.AllViews,
			Owner:    owner,
			TTL:      ttl,
		})
		if err != nil {
			writeLocalJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		writeLocalJSON(w, http.StatusOK, recs)
	})
	mux.HandleFunc("POST /api/checkin", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Target  string `json:"target"`
			Message string `json:"message"`
			Force   bool   `json:"force"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			writeLocalJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
			return
		}
		if err := e.Checkin(r.Context(), wsDir, req.Target, CheckinOptions{
			Message: req.Message,
			Force:   req.Force,
			Owner:   owner,
		}); err != nil {
			writeLocalJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeLocalJSON(w, http.StatusOK, map[string]string{"status": "checked_in"})
	})
	mux.HandleFunc("POST /api/cancel", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Target string `json:"target"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			writeLocalJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
			return
		}
		if err := e.Cancel(r.Context(), wsDir, req.Target, owner); err != nil {
			writeLocalJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeLocalJSON(w, http.StatusOK, map[string]string{"status": "canceled"})
	})
	mux.HandleFunc("POST /api/update", func(w http.ResponseWriter, r *http.Request) {
		st, err := e.Update(r.Context(), wsDir)
		if err != nil {
			writeLocalJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeLocalJSON(w, http.StatusOK, st)
	})
	return mux
}

func writeLocalJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
