package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/castor-eda/castor/internal/lock"
)

func TestLockTTLExpiryRenewAndMetrics(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "castor.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	ts := httptest.NewServer(NewHandler(store, Config{}))
	defer ts.Close()

	// Acquire a lock with 1s TTL.
	body, _ := json.Marshal(lock.AcquireRequest{
		Repo:       "https://git.example.com/pll.git",
		Target:     "pll/vco/layout",
		Owner:      "alice",
		Host:       "eda01",
		Workspace:  "/ws/a",
		TTLSeconds: 1,
	})
	resp, err := http.Post(ts.URL+"/api/v1/locks", "application/json", bytes.NewReader(body))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("acquire failed: err=%v status=%v", err, resp)
	}
	var lk lock.Lock
	_ = json.NewDecoder(resp.Body).Decode(&lk)
	resp.Body.Close()
	if lk.ExpiresAt == nil {
		t.Fatalf("expected expires_at to be set")
	}

	// Renew the lock for 60s.
	renewBody, _ := json.Marshal(lock.RenewRequest{
		Repo:       lk.Repo,
		Target:     lk.Target,
		Owner:      "alice",
		TTLSeconds: 60,
	})
	rResp, err := http.Post(ts.URL+"/api/v1/locks/renew", "application/json", bytes.NewReader(renewBody))
	if err != nil || rResp.StatusCode != http.StatusOK {
		t.Fatalf("renew failed: err=%v status=%v", err, rResp)
	}
	rResp.Body.Close()

	// Metrics endpoint should expose active locks and acquired counter.
	mResp, err := http.Get(ts.URL + "/metrics")
	if err != nil || mResp.StatusCode != http.StatusOK {
		t.Fatalf("metrics failed: err=%v", err)
	}
	rawMetrics, _ := io.ReadAll(mResp.Body)
	mResp.Body.Close()
	metricsStr := string(rawMetrics)
	if !strings.Contains(metricsStr, "castord_active_locks 1") ||
		!strings.Contains(metricsStr, "castord_locks_acquired_total 1") {
		t.Fatalf("unexpected metrics output:\n%s", metricsStr)
	}

	// Force-set expires_at into the past and verify bob can immediately acquire.
	past := time.Now().UTC().Add(-2 * time.Second).Format(time.RFC3339Nano)
	if _, err := store.db.Exec(`UPDATE locks SET expires_at = ? WHERE id = ?`, past, lk.ID); err != nil {
		t.Fatalf("update expires_at: %v", err)
	}

	bobBody, _ := json.Marshal(lock.AcquireRequest{
		Repo:      lk.Repo,
		Target:    lk.Target,
		Owner:     "bob",
		Host:      "eda02",
		Workspace: "/ws/b",
	})
	bResp, err := http.Post(ts.URL+"/api/v1/locks", "application/json", bytes.NewReader(bobBody))
	if err != nil || bResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected bob to acquire expired lock, got err=%v status=%v", err, bResp)
	}
	bResp.Body.Close()
}

func TestSSEBroadcastOnLockAcquire(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "castor.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	ts := httptest.NewServer(NewHandler(store, Config{}))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/v1/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("connect SSE: %v", err)
	}
	defer resp.Body.Close()

	scanner := bufio.NewScanner(resp.Body)
	// Read initial connected event.
	if !scanner.Scan() || !strings.Contains(scanner.Text(), "event: connected") {
		t.Fatalf("expected connected event, got %q", scanner.Text())
	}

	// Trigger a lock acquire in background.
	go func() {
		body, _ := json.Marshal(lock.AcquireRequest{
			Repo:      "https://git.example.com/pll.git",
			Target:    "pll/vco/schematic",
			Owner:     "alice",
			Host:      "eda01",
			Workspace: "/ws/a",
		})
		r, err := http.Post(ts.URL+"/api/v1/locks", "application/json", bytes.NewReader(body))
		if err == nil {
			r.Body.Close()
		}
	}()

	gotUpdate := false
	for scanner.Scan() {
		if strings.Contains(scanner.Text(), "lock.acquired") {
			gotUpdate = true
			break
		}
	}
	if !gotUpdate {
		t.Fatalf("did not receive lock.acquired SSE event")
	}
}
