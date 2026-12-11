package lock

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type HTTPBackend struct {
	baseURL    string
	token      string
	adminToken string
	client     *http.Client
}

func NewHTTPBackend(baseURL, token, adminToken string) *HTTPBackend {
	return &HTTPBackend{
		baseURL:    strings.TrimRight(baseURL, "/"),
		token:      token,
		adminToken: adminToken,
		client:     &http.Client{Timeout: 15 * time.Second},
	}
}

func (b *HTTPBackend) doJSON(ctx context.Context, method, path string, body any, admin bool) (int, []byte, error) {
	var bodyReader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, b.baseURL+path, bodyReader)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if b.token != "" {
		req.Header.Set("Authorization", "Bearer "+b.token)
	}
	if admin && b.adminToken != "" {
		req.Header.Set("X-Admin-Token", b.adminToken)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, respBody, nil
}

func (b *HTTPBackend) Health(ctx context.Context) error {
	status, raw, err := b.doJSON(ctx, http.MethodGet, "/api/v1/health", nil, false)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("lock server health check failed (%d): %s", status, strings.TrimSpace(string(raw)))
	}
	return nil
}

func (b *HTTPBackend) Acquire(ctx context.Context, req AcquireRequest) (Lock, error) {
	status, raw, err := b.doJSON(ctx, http.MethodPost, "/api/v1/locks", req, false)
	if err != nil {
		return Lock{}, err
	}
	if status == http.StatusConflict {
		var payload struct {
			Existing Lock   `json:"existing"`
			Error    string `json:"error"`
		}
		if jsonErr := json.Unmarshal(raw, &payload); jsonErr == nil && payload.Existing.Target != "" {
			return Lock{}, &LockConflictError{Existing: payload.Existing}
		}
		return Lock{}, fmt.Errorf("%w: %s", ErrAlreadyLocked, strings.TrimSpace(string(raw)))
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return Lock{}, fmt.Errorf("acquire lock failed (%d): %s", status, strings.TrimSpace(string(raw)))
	}
	var acquired Lock
	if err := json.Unmarshal(raw, &acquired); err != nil {
		return Lock{}, err
	}
	return acquired, nil
}

func (b *HTTPBackend) Release(ctx context.Context, req ReleaseRequest) error {
	status, raw, err := b.doJSON(ctx, http.MethodDelete, "/api/v1/locks", req, req.Force)
	if err != nil {
		return err
	}
	switch status {
	case http.StatusOK, http.StatusNoContent:
		return nil
	case http.StatusNotFound:
		return ErrLockNotFound
	case http.StatusForbidden:
		return fmt.Errorf("%w: %s", ErrNotLockOwner, strings.TrimSpace(string(raw)))
	default:
		return fmt.Errorf("release lock failed (%d): %s", status, strings.TrimSpace(string(raw)))
	}
}

func (b *HTTPBackend) List(ctx context.Context, repo string) ([]Lock, error) {
	path := "/api/v1/locks"
	if repo != "" {
		path += "?repo=" + url.QueryEscape(repo)
	}
	status, raw, err := b.doJSON(ctx, http.MethodGet, path, nil, false)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("list locks failed (%d): %s", status, strings.TrimSpace(string(raw)))
	}
	var payload struct {
		Locks []Lock `json:"locks"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	return payload.Locks, nil
}

func (b *HTTPBackend) Get(ctx context.Context, repo, target string) (*Lock, error) {
	locks, err := b.List(ctx, repo)
	if err != nil {
		return nil, err
	}
	for _, l := range locks {
		if l.Target == target {
			cp := l
			return &cp, nil
		}
	}
	return nil, nil
}
