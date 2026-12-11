package server

import (
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/castor-eda/castor/internal/catalog"
	"github.com/castor-eda/castor/internal/lock"
)

func tokenMatches(actual, expected string) bool {
	if expected == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) == 1
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	return json.NewDecoder(r.Body).Decode(dst)
}

//go:embed ui.html
var uiHTML []byte

type Config struct {
	Token      string
	LeadToken  string
	AdminToken string
}

type Handler struct {
	store *Store
	cfg   Config
	mux   *http.ServeMux
}

func NewHandler(store *Store, cfg Config) http.Handler {
	h := &Handler{
		store: store,
		cfg:   cfg,
		mux:   http.NewServeMux(),
	}
	h.mux.HandleFunc("GET /", h.handleUI)
	h.mux.HandleFunc("GET /api/v1/health", h.handleHealth)
	h.mux.HandleFunc("GET /api/v1/locks", h.withAuth(h.handleListLocks))
	h.mux.HandleFunc("POST /api/v1/locks", h.withAuth(h.handleAcquireLock))
	h.mux.HandleFunc("DELETE /api/v1/locks", h.withAuth(h.handleReleaseLock))
	h.mux.HandleFunc("GET /api/v1/catalog", h.withAuth(h.handleListCatalog))
	h.mux.HandleFunc("POST /api/v1/catalog/releases", h.withAuth(h.withLeadAuth(h.handlePublishRelease)))
	h.mux.HandleFunc("POST /api/v1/catalog/promote", h.withAuth(h.withLeadAuth(h.handlePromoteRelease)))
	h.mux.HandleFunc("POST /api/v1/where-used/register", h.withAuth(h.withLeadAuth(h.handleRegisterDeps)))
	h.mux.HandleFunc("GET /api/v1/where-used", h.withAuth(h.handleWhereUsed))
	h.mux.HandleFunc("GET /api/v1/audit", h.withAuth(h.handleAudit))
	return h.mux
}

func (h *Handler) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.cfg.Token != "" {
			auth := strings.TrimSpace(r.Header.Get("Authorization"))
			expected := "Bearer " + h.cfg.Token
			if !tokenMatches(auth, expected) {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
				return
			}
		}
		next(w, r)
	}
}

func (h *Handler) withLeadAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.cfg.LeadToken != "" || h.cfg.AdminToken != "" {
			leadHdr := r.Header.Get("X-Lead-Token")
			adminHdr := r.Header.Get("X-Admin-Token")
			validLead := tokenMatches(leadHdr, h.cfg.LeadToken)
			validAdmin := tokenMatches(adminHdr, h.cfg.AdminToken)
			if !validLead && !validAdmin {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "valid X-Lead-Token or X-Admin-Token required"})
				return
			}
		}
		next(w, r)
	}
}

func (h *Handler) handleUI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(uiHTML)
}

func (h *Handler) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *Handler) handleListLocks(w http.ResponseWriter, r *http.Request) {
	repo := r.URL.Query().Get("repo")
	locks, err := h.store.List(r.Context(), repo)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if locks == nil {
		locks = []lock.Lock{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"locks": locks})
}

func (h *Handler) handleAcquireLock(w http.ResponseWriter, r *http.Request) {
	var req lock.AcquireRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	if req.Repo == "" || req.Target == "" || req.Owner == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "repo, target, and owner are required"})
		return
	}
	lk, err := h.store.Acquire(r.Context(), req)
	if err != nil {
		var conflict *lock.LockConflictError
		if errors.As(err, &conflict) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":    conflict.Error(),
				"existing": conflict.Existing,
			})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, lk)
}

func (h *Handler) handleReleaseLock(w http.ResponseWriter, r *http.Request) {
	var req lock.ReleaseRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	if req.Repo == "" || req.Target == "" || req.Owner == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "repo, target, and owner are required"})
		return
	}
	if req.Force {
		if !tokenMatches(r.Header.Get("X-Admin-Token"), h.cfg.AdminToken) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "valid X-Admin-Token required for force unlock"})
			return
		}
	}
	if err := h.store.Release(r.Context(), req); err != nil {
		switch {
		case errors.Is(err, lock.ErrLockNotFound):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		case errors.Is(err, lock.ErrNotLockOwner):
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
		default:
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "released"})
}

func (h *Handler) handleListCatalog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	releases, err := h.store.ListReleases(r.Context(), q.Get("ip"), q.Get("state"), q.Get("version"))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if releases == nil {
		releases = []catalog.Release{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"releases": releases})
}

func (h *Handler) handlePublishRelease(w http.ResponseWriter, r *http.Request) {
	var req catalog.PublishRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	if req.IPName == "" || req.Version == "" || req.Repo == "" || req.CommitSHA == "" || req.Actor == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ip_name, version, repo, commit_sha, and actor are required"})
		return
	}
	rel, err := h.store.PublishRelease(r.Context(), req)
	if err != nil {
		switch {
		case errors.Is(err, ErrReleaseExists):
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		case errors.Is(err, catalog.ErrInvalidState):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		default:
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		}
		return
	}
	writeJSON(w, http.StatusCreated, rel)
}

func (h *Handler) handlePromoteRelease(w http.ResponseWriter, r *http.Request) {
	var req catalog.PromoteRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	if req.IPName == "" || req.Version == "" || req.ToState == "" || req.Actor == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ip_name, version, to_state, and actor are required"})
		return
	}
	rel, err := h.store.PromoteRelease(r.Context(), req)
	if err != nil {
		switch {
		case errors.Is(err, ErrReleaseNotFound):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		case errors.Is(err, catalog.ErrReleaseFrozen):
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		case errors.Is(err, catalog.ErrInvalidState), errors.Is(err, catalog.ErrInvalidAdvance):
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		default:
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		}
		return
	}
	writeJSON(w, http.StatusOK, rel)
}

func (h *Handler) handleRegisterDeps(w http.ResponseWriter, r *http.Request) {
	var req catalog.RegisterDepsRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json body"})
		return
	}
	if req.Project == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "project is required"})
		return
	}
	if err := h.store.RegisterProjectDeps(r.Context(), req); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "registered"})
}

func (h *Handler) handleWhereUsed(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	deps, err := h.store.WhereUsed(r.Context(), q.Get("ip"), q.Get("version"))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if deps == nil {
		deps = []catalog.ProjectDep{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"dependencies": deps})
}

func (h *Handler) handleAudit(w http.ResponseWriter, r *http.Request) {
	entries, err := h.store.ListAudit(r.Context(), 50)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if entries == nil {
		entries = []AuditEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"audit": entries})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
