package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/castor-eda/castor/internal/catalog"
	"github.com/castor-eda/castor/internal/lock"
)

func TestConcurrentLockRace(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "castor.db")
	store, err := OpenStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	ts := httptest.NewServer(NewHandler(store, Config{AdminToken: "secret-admin"}))
	defer ts.Close()

	client := lock.NewHTTPBackend(ts.URL, "", "secret-admin")

	const workers = 50
	var successCount atomic.Int32
	var conflictCount atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := client.Acquire(t.Context(), lock.AcquireRequest{
				Repo:      "https://example.com/pll.git",
				Target:    "pll_analog/vco/layout",
				Owner:     "user",
				Host:      "eda01",
				Workspace: "/ws/user",
			})
			if err == nil {
				successCount.Add(1)
				return
			}
			if errors.Is(err, lock.ErrAlreadyLocked) {
				conflictCount.Add(1)
				return
			}
			t.Errorf("unexpected error: %v", err)
		}()
	}

	close(start)
	wg.Wait()

	if successCount.Load() != 1 || conflictCount.Load() != workers-1 {
		t.Fatalf("expected 1 success and %d conflicts, got %d success and %d conflicts",
			workers-1, successCount.Load(), conflictCount.Load())
	}

	if err := client.Release(t.Context(), lock.ReleaseRequest{
		Repo:   "https://example.com/pll.git",
		Target: "pll_analog/vco/layout",
		Owner:  "admin",
		Force:  true,
	}); err != nil {
		t.Fatalf("force unlock failed: %v", err)
	}
}

func TestCatalogRBACAndWhereUsed(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "castor.db")
	store, err := OpenStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	ts := httptest.NewServer(NewHandler(store, Config{
		LeadToken:  "lead-tok",
		AdminToken: "admin-tok",
	}))
	defer ts.Close()

	designer := catalog.NewClient(ts.URL, "", "", "")
	lead := catalog.NewClient(ts.URL, "", "lead-tok", "")

	_, err = designer.PublishRelease(t.Context(), catalog.PublishRequest{
		IPName:    "pll_core",
		Version:   "v1.0.0",
		Repo:      "https://example.com/pll.git",
		CommitSHA: "abcdef1234",
		Actor:     "designer1",
	})
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected 403 for designer publish, got: %v", err)
	}

	rel, err := lead.PublishRelease(t.Context(), catalog.PublishRequest{
		IPName:    "pll_core",
		Version:   "v1.0.0",
		Repo:      "https://example.com/pll.git",
		CommitSHA: "abcdef1234",
		Actor:     "lead1",
	})
	if err != nil {
		t.Fatalf("lead publish failed: %v", err)
	}
	if rel.State != catalog.StateDraft {
		t.Fatalf("expected DRAFT, got %s", rel.State)
	}

	rel, err = lead.PromoteRelease(t.Context(), catalog.PromoteRequest{
		IPName:  "pll_core",
		Version: "v1.0.0",
		ToState: catalog.StateFrozen,
		Actor:   "lead1",
	})
	if err != nil || rel.State != catalog.StateFrozen {
		t.Fatalf("promote to FROZEN failed: %v", err)
	}

	_, err = lead.PromoteRelease(t.Context(), catalog.PromoteRequest{
		IPName:  "pll_core",
		Version: "v1.0.0",
		ToState: catalog.StateVerified,
		Actor:   "lead1",
	})
	if err == nil || !strings.Contains(err.Error(), "409") {
		t.Fatalf("expected 409 immutable frozen error, got: %v", err)
	}

	if err := lead.RegisterProjectDeps(t.Context(), catalog.RegisterDepsRequest{
		Project:        "chip_top",
		ProjectVersion: "main",
		Actor:          "lead1",
		Deps: []catalog.ProjectDep{
			{IPName: "pll_core", IPVersion: "v1.0.0", CommitSHA: "abcdef1234"},
		},
	}); err != nil {
		t.Fatalf("register deps failed: %v", err)
	}

	deps, err := designer.WhereUsed(t.Context(), "pll_core", "")
	if err != nil || len(deps) != 1 || deps[0].Project != "chip_top" {
		t.Fatalf("unexpected where-used result: %+v, err=%v", deps, err)
	}

	resp, err := http.Get(ts.URL + "/")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("expected UI 200 OK, got status=%v err=%v", resp, err)
	}
	_ = resp.Body.Close()
}
