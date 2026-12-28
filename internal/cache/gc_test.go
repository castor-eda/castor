package cache

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/castor-eda/castor/internal/git"
)

func TestCacheGC(t *testing.T) {
	root := t.TempDir()
	store, err := NewStore(root, git.NewClient())
	if err != nil {
		t.Fatalf("new store: %v", err)
	}

	oldSnap := filepath.Join(root, "snapshots", "repo_old", "11111111")
	freshSnap := filepath.Join(root, "snapshots", "repo_fresh", "22222222")
	if err := os.MkdirAll(oldSnap, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(freshSnap, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldSnap, "layout.oa"), []byte("old-data"), 0444); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(freshSnap, "layout.oa"), []byte("fresh-data"), 0444); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(oldSnap, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	dryRep, err := store.GC(24*time.Hour, true)
	if err != nil {
		t.Fatalf("dry-run GC: %v", err)
	}
	if dryRep.Scanned != 2 || dryRep.Removed != 1 || dryRep.ReclaimedBytes != 8 {
		t.Fatalf("unexpected dry-run report: %+v", dryRep)
	}
	if _, err := os.Stat(oldSnap); err != nil {
		t.Fatalf("dry-run should not delete oldSnap")
	}

	rep, err := store.GC(24*time.Hour, false)
	if err != nil {
		t.Fatalf("GC: %v", err)
	}
	if rep.Removed != 1 {
		t.Fatalf("expected 1 removed, got %+v", rep)
	}
	if _, err := os.Stat(oldSnap); !os.IsNotExist(err) {
		t.Fatalf("expected oldSnap to be removed")
	}
	if _, err := os.Stat(filepath.Dir(oldSnap)); !os.IsNotExist(err) {
		t.Fatalf("expected empty parent repo dir to be removed")
	}
	if _, err := os.Stat(freshSnap); err != nil {
		t.Fatalf("expected freshSnap to remain: %v", err)
	}
}
