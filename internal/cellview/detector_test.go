package cellview

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInspectOAAndHygiene(t *testing.T) {
	tmp := t.TempDir()
	viewDir := filepath.Join(tmp, "oa", "pll_analog", "vco", "layout")
	if err := os.MkdirAll(viewDir, 0755); err != nil {
		t.Fatal(err)
	}

	files := map[string]string{
		"master.tag":       "-- Master.tag File, Rev:1.0\nlayout.oa\n",
		"data.dm":          "dm",
		"layout.oa":        "binary-oa-data",
		"layout.oa.cdslck": "user=alice host=eda01 pid=1234",
		"thumbnail_0.png":  "png",
		"cds.log":          "log",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(viewDir, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}

	cv, err := InspectCellViewDir("pll_analog", "vco", "layout", viewDir, "oa/pll_analog/vco/layout")
	if err != nil {
		t.Fatalf("inspect failed: %v", err)
	}
	if cv.Format != FormatOA {
		t.Fatalf("expected FormatOA, got %s", cv.Format)
	}
	if cv.Anchor != "oa/pll_analog/vco/layout/master.tag" {
		t.Fatalf("unexpected anchor: %s", cv.Anchor)
	}
	if len(cv.Files) != 3 {
		t.Fatalf("expected 3 tracked files, got %v", cv.Files)
	}

	locks, err := FindActiveCdsLocks(viewDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(locks) != 1 || locks[0].Name != "layout.oa.cdslck" {
		t.Fatalf("expected 1 active cdslck, got %+v", locks)
	}
}
