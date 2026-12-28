package server

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type cachedResp struct {
	status      int
	contentType string
	body        []byte
	expiresAt   time.Time
}

// EdgeProxy serves read-only control plane queries from a local TTL cache at
// remote sites and forwards mutations + SSE streams to the primary castord.
type EdgeProxy struct {
	upstream *url.URL
	ttl      time.Duration
	client   *http.Client

	mu    sync.RWMutex
	cache map[string]cachedResp
}

func NewEdgeProxy(upstreamURL string, ttl time.Duration) (*EdgeProxy, error) {
	u, err := url.Parse(strings.TrimRight(upstreamURL, "/"))
	if err != nil {
		return nil, err
	}
	if ttl <= 0 {
		ttl = 15 * time.Second
	}
	return &EdgeProxy{
		upstream: u,
		ttl:      ttl,
		client:   &http.Client{Timeout: 30 * time.Second},
		cache:    make(map[string]cachedResp),
	}, nil
}

func (e *EdgeProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(uiHTML)
		return
	}

	cacheable := r.Method == http.MethodGet &&
		(r.URL.Path == "/api/v1/locks" || r.URL.Path == "/api/v1/catalog" || r.URL.Path == "/api/v1/where-used")
	key := r.URL.RequestURI()

	if cacheable {
		e.mu.RLock()
		entry, ok := e.cache[key]
		e.mu.RUnlock()
		if ok && time.Now().Before(entry.expiresAt) {
			w.Header().Set("Content-Type", entry.contentType)
			w.Header().Set("X-Castor-Edge-Cache", "HIT")
			w.WriteHeader(entry.status)
			_, _ = w.Write(entry.body)
			return
		}
	}

	target := e.upstream.String() + r.URL.RequestURI()
	outReq, err := http.NewRequestWithContext(r.Context(), r.Method, target, r.Body)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	for _, hdr := range []string{"Authorization", "Content-Type", "X-Lead-Token", "X-Admin-Token", "Accept"} {
		if v := r.Header.Get(hdr); v != "" {
			outReq.Header.Set(hdr, v)
		}
	}

	resp, err := e.client.Do(outReq)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "upstream castord unreachable: " + err.Error()})
		return
	}
	defer resp.Body.Close()

	// Invalidate edge read cache on any mutation.
	if r.Method != http.MethodGet {
		e.mu.Lock()
		e.cache = make(map[string]cachedResp)
		e.mu.Unlock()
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}

	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "application/json"
	}
	if cacheable && resp.StatusCode == http.StatusOK {
		e.mu.Lock()
		e.cache[key] = cachedResp{
			status:      resp.StatusCode,
			contentType: ct,
			body:        body,
			expiresAt:   time.Now().Add(e.ttl),
		}
		e.mu.Unlock()
		w.Header().Set("X-Castor-Edge-Cache", "MISS")
	}

	w.Header().Set("Content-Type", ct)
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(body)
}
