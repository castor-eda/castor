package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/castor-eda/castor/internal/lock"
)

func TestCellViewACLPolicy(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "castor.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	acl := &ACLPolicy{
		DefaultEffect: "deny",
		Rules: []ACLRule{
			{Actor: "contractor_*", Target: "pll_analog/vco/*", Actions: []string{"lock", "unlock", "renew"}, Effect: "allow"},
			{Actor: "contractor_*", Target: "bandgap/*", Actions: []string{"*"}, Effect: "deny", Reason: "restricted IP"},
			{Actor: "alice", Target: "*", Actions: []string{"*"}, Effect: "allow"},
		},
	}

	ts := httptest.NewServer(NewHandler(store, Config{ACL: acl}))
	defer ts.Close()

	// Contractor allowed on pll_analog/vco/layout.
	okReq, _ := json.Marshal(lock.AcquireRequest{
		Repo: "analog/pll", Target: "pll_analog/vco/layout", Owner: "contractor_bob", Host: "eda01", Workspace: "/ws",
	})
	resp, err := http.Post(ts.URL+"/api/v1/locks", "application/json", bytes.NewReader(okReq))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected contractor lock on pll_analog/vco/layout to succeed, got err=%v status=%v", err, resp)
	}
	resp.Body.Close()

	// Contractor denied on bandgap/ref/schematic.
	denyReq, _ := json.Marshal(lock.AcquireRequest{
		Repo: "analog/bg", Target: "bandgap/ref/schematic", Owner: "contractor_bob", Host: "eda01", Workspace: "/ws",
	})
	dResp, err := http.Post(ts.URL+"/api/v1/locks", "application/json", bytes.NewReader(denyReq))
	if err != nil || dResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for contractor on bandgap, got err=%v status=%v", err, dResp)
	}
	dResp.Body.Close()
}

func TestEdgeProxyCacheAndInvalidation(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "castor.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	primary := httptest.NewServer(NewHandler(store, Config{}))
	defer primary.Close()

	edge, err := NewEdgeProxy(primary.URL, 30*time.Second)
	if err != nil {
		t.Fatalf("new edge: %v", err)
	}
	edgeSrv := httptest.NewServer(edge)
	defer edgeSrv.Close()

	r1, err := http.Get(edgeSrv.URL + "/api/v1/locks")
	if err != nil || r1.Header.Get("X-Castor-Edge-Cache") != "MISS" {
		t.Fatalf("expected MISS on first read, got %q", r1.Header.Get("X-Castor-Edge-Cache"))
	}
	r1.Body.Close()

	r2, err := http.Get(edgeSrv.URL + "/api/v1/locks")
	if err != nil || r2.Header.Get("X-Castor-Edge-Cache") != "HIT" {
		t.Fatalf("expected HIT on cached read, got %q", r2.Header.Get("X-Castor-Edge-Cache"))
	}
	r2.Body.Close()

	// Write through edge proxy must invalidate cache.
	acq, _ := json.Marshal(lock.AcquireRequest{
		Repo: "analog/pll", Target: "pll_analog/vco/layout", Owner: "alice", Host: "eda01", Workspace: "/ws",
	})
	wResp, err := http.Post(edgeSrv.URL+"/api/v1/locks", "application/json", bytes.NewReader(acq))
	if err != nil || wResp.StatusCode != http.StatusCreated {
		t.Fatalf("write through edge failed: err=%v status=%v", err, wResp)
	}
	wResp.Body.Close()

	r3, err := http.Get(edgeSrv.URL + "/api/v1/locks")
	if err != nil || r3.Header.Get("X-Castor-Edge-Cache") != "MISS" {
		t.Fatalf("expected MISS after mutation invalidation, got %q", r3.Header.Get("X-Castor-Edge-Cache"))
	}
	r3.Body.Close()
}
