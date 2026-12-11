package cache

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestHardlinkAndCopyOnWriteInodes(t *testing.T) {
	tmp := t.TempDir()
	snapDir := filepath.Join(tmp, "snap")
	wsCellDir := filepath.Join(tmp, "ws", "oa", "pll", "vco", "layout")

	if err := os.MkdirAll(filepath.Join(snapDir, "oa", "pll", "vco", "layout"), 0755); err != nil {
		t.Fatal(err)
	}
	snapFile := filepath.Join(snapDir, "oa", "pll", "vco", "layout", "layout.oa")
	if err := os.WriteFile(snapFile, []byte("original-oa"), 0444); err != nil {
		t.Fatal(err)
	}

	wsRoot := filepath.Join(tmp, "ws")
	if err := MaterializeReadOnly(snapDir, wsRoot, nil); err != nil {
		t.Fatalf("materialize failed: %v", err)
	}

	wsFile := filepath.Join(wsCellDir, "layout.oa")
	snapInfo, err := os.Stat(snapFile)
	if err != nil {
		t.Fatal(err)
	}
	wsInfo, err := os.Stat(wsFile)
	if err != nil {
		t.Fatal(err)
	}
	if wsInfo.Mode().Perm() != 0444 {
		t.Fatalf("expected 0444 permission, got %o", wsInfo.Mode().Perm())
	}

	snapIno := snapInfo.Sys().(*syscall.Stat_t).Ino
	wsIno := wsInfo.Sys().(*syscall.Stat_t).Ino
	if snapIno != wsIno {
		t.Fatalf("expected shared inode before checkout (%d != %d)", snapIno, wsIno)
	}

	if err := CopyOnWriteDir(wsCellDir); err != nil {
		t.Fatalf("cow failed: %v", err)
	}
	wsAfterInfo, err := os.Stat(wsFile)
	if err != nil {
		t.Fatal(err)
	}
	if wsAfterInfo.Mode().Perm() != 0644 {
		t.Fatalf("expected 0644 after cow, got %o", wsAfterInfo.Mode().Perm())
	}
	wsAfterIno := wsAfterInfo.Sys().(*syscall.Stat_t).Ino
	if wsAfterIno == snapIno {
		t.Fatalf("expected new inode after CopyOnWriteDir")
	}

	if err := os.WriteFile(wsFile, []byte("edited-oa"), 0644); err != nil {
		t.Fatal(err)
	}
	snapContent, err := os.ReadFile(snapFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(snapContent) != "original-oa" {
		t.Fatalf("cache snapshot mutated! got %q", string(snapContent))
	}
}
