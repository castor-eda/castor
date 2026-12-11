package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/castor-eda/castor/internal/catalog"
	"github.com/castor-eda/castor/internal/lock"
	"github.com/castor-eda/castor/internal/manifest"
	"github.com/castor-eda/castor/internal/server"
)

func runGitTestCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s in %s failed: %v\n%s", strings.Join(args, " "), dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func createSeedRepo(t *testing.T, root, name string, files map[string]string, tag string) string {
	t.Helper()
	bare := filepath.Join(root, "remotes", name+".git")
	work := filepath.Join(root, "seed", name)

	runGitTestCmd(t, "", "init", "--bare", "--initial-branch=main", bare)
	runGitTestCmd(t, "", "clone", bare, work)
	runGitTestCmd(t, work, "config", "user.name", "seed")
	runGitTestCmd(t, work, "config", "user.email", "seed@example.com")

	for rel, body := range files {
		full := filepath.Join(work, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}

	runGitTestCmd(t, work, "add", ".")
	runGitTestCmd(t, work, "commit", "-m", "initial commit")
	runGitTestCmd(t, work, "push", "-u", "origin", "main")
	if tag != "" {
		runGitTestCmd(t, work, "tag", tag)
		runGitTestCmd(t, work, "push", "origin", tag)
	}
	return bare
}

func TestEndToEndMultiUserFlow(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	pdkBare := createSeedRepo(t, tmp, "pdk", map[string]string{
		"libs/pdk_devices/nmos/symbol/master.tag": "-- Master.tag\nsymbol.oa\n",
		"libs/pdk_devices/nmos/symbol/symbol.oa":  "pdk-symbol-v1",
	}, "v1.0.0")

	pllBare := createSeedRepo(t, tmp, "pll", map[string]string{
		"oa/pll_analog/vco/layout/master.tag":    "-- Master.tag\nlayout.oa\n",
		"oa/pll_analog/vco/layout/data.dm":       "dm-v1",
		"oa/pll_analog/vco/layout/layout.oa":     "layout-v1",
		"oa/pll_analog/vco/schematic/master.tag": "-- Master.tag\nsch.oa\n",
		"oa/pll_analog/vco/schematic/sch.oa":     "sch-v1",
	}, "")

	store, err := server.OpenStore(filepath.Join(tmp, "castor.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	srv := httptest.NewServer(server.NewHandler(store, server.Config{
		LeadToken:  "lead-secret",
		AdminToken: "admin-secret",
	}))
	defer srv.Close()

	cacheDir := filepath.Join(tmp, "shared_cache")
	manifestPath := filepath.Join(tmp, "castor.yaml")
	m := &manifest.Manifest{
		Version: 1,
		Project: "chip_top",
		LockBackend: manifest.LockBackendConfig{
			Type:      manifest.BackendServer,
			URL:       srv.URL,
			LeadToken: "lead-secret",
		},
		Cache: manifest.CacheConfig{Dir: cacheDir},
		IPs: []manifest.IPSpec{
			{
				Name:     "pdk_base",
				Repo:     pdkBare,
				Ref:      "v1.0.0",
				Mode:     manifest.ModeReadOnly,
				MinState: "DRC_CLEAN",
				Libraries: []manifest.LibrarySpec{
					{Name: "pdk_devices", Path: "libs/pdk_devices"},
				},
			},
			{
				Name: "pll_core",
				Repo: pllBare,
				Ref:  "main",
				Mode: manifest.ModeEditable,
				Libraries: []manifest.LibrarySpec{
					{Name: "pll_analog", Path: "oa/pll_analog"},
				},
			},
		},
	}
	if err := manifest.SaveManifest(manifestPath, m); err != nil {
		t.Fatal(err)
	}

	eng := NewEngine()
	wsAlice := filepath.Join(tmp, "ws_alice")
	wsBob := filepath.Join(tmp, "ws_bob")

	if _, gateErr := eng.Create(ctx, CreateOptions{ManifestPath: manifestPath, DestDir: wsAlice}); gateErr == nil || !strings.Contains(gateErr.Error(), "release gate failed") {
		t.Fatalf("expected release gate failure before pdk_base promotion, got: %v", gateErr)
	}

	catClient := catalog.NewClient(srv.URL, "", "lead-secret", "")
	pdkSHA := runGitTestCmd(t, filepath.Join(tmp, "seed", "pdk"), "rev-parse", "v1.0.0^{commit}")
	if _, err := catClient.PublishRelease(ctx, catalog.PublishRequest{
		IPName:    "pdk_base",
		Version:   "v1.0.0",
		Repo:      pdkBare,
		CommitSHA: pdkSHA,
		State:     catalog.StateDraft,
		Actor:     "lead",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := catClient.PromoteRelease(ctx, catalog.PromoteRequest{
		IPName:  "pdk_base",
		Version: "v1.0.0",
		ToState: catalog.StateDRCClean,
		Actor:   "lead",
	}); err != nil {
		t.Fatal(err)
	}

	stAlice, err := eng.Create(ctx, CreateOptions{ManifestPath: manifestPath, DestDir: wsAlice})
	if err != nil {
		t.Fatalf("alice create failed: %v", err)
	}
	stBob, err := eng.Create(ctx, CreateOptions{ManifestPath: manifestPath, DestDir: wsBob})
	if err != nil {
		t.Fatalf("bob create failed: %v", err)
	}

	runGitTestCmd(t, stAlice.IPs["pll_core"].WorkDir, "config", "user.name", "alice")
	runGitTestCmd(t, stAlice.IPs["pll_core"].WorkDir, "config", "user.email", "alice@example.com")
	runGitTestCmd(t, stBob.IPs["pll_core"].WorkDir, "config", "user.name", "bob")
	runGitTestCmd(t, stBob.IPs["pll_core"].WorkDir, "config", "user.email", "bob@example.com")

	cdsRaw, err := os.ReadFile(filepath.Join(wsAlice, "cds.lib"))
	if err != nil {
		t.Fatal(err)
	}
	cdsStr := string(cdsRaw)
	if !strings.Contains(cdsStr, "DEFINE pdk_devices "+filepath.Join(stAlice.IPs["pdk_base"].SnapshotDir, "libs/pdk_devices")) {
		t.Fatalf("expected Tier 1 readonly lib in cds.lib, got:\n%s", cdsStr)
	}
	if !strings.Contains(cdsStr, "DEFINE pll_analog "+filepath.Join(wsAlice, "ips/pll_core/oa/pll_analog")) {
		t.Fatalf("expected Tier 2 editable lib in cds.lib, got:\n%s", cdsStr)
	}

	aliceLayout := filepath.Join(wsAlice, "ips/pll_core/oa/pll_analog/vco/layout/layout.oa")
	snapLayout := filepath.Join(stAlice.IPs["pll_core"].SnapshotDir, "oa/pll_analog/vco/layout/layout.oa")

	snapStat, _ := os.Stat(snapLayout)
	aliceStat, _ := os.Stat(aliceLayout)
	if aliceStat.Mode().Perm() != 0444 {
		t.Fatalf("expected 0444 before checkout, got %o", aliceStat.Mode().Perm())
	}
	if snapStat.Sys().(*syscall.Stat_t).Ino != aliceStat.Sys().(*syscall.Stat_t).Ino {
		t.Fatalf("expected Alice layout.oa to share inode with cache before checkout")
	}

	if _, err := eng.Checkout(ctx, wsAlice, "pll_analog/vco/layout", CheckoutOptions{Owner: "alice"}); err != nil {
		t.Fatalf("alice checkout failed: %v", err)
	}
	aliceAfterStat, _ := os.Stat(aliceLayout)
	if aliceAfterStat.Mode().Perm() != 0644 {
		t.Fatalf("expected 0644 after checkout, got %o", aliceAfterStat.Mode().Perm())
	}
	if snapStat.Sys().(*syscall.Stat_t).Ino == aliceAfterStat.Sys().(*syscall.Stat_t).Ino {
		t.Fatalf("expected CoW inode break on checkout")
	}

	_, bobErr := eng.Checkout(ctx, wsBob, "pll_analog/vco/layout", CheckoutOptions{Owner: "bob"})
	if !errors.Is(bobErr, lock.ErrAlreadyLocked) || !strings.Contains(bobErr.Error(), "alice") {
		t.Fatalf("expected ErrAlreadyLocked by alice, got: %v", bobErr)
	}

	if err := os.WriteFile(aliceLayout, []byte("layout-v2-by-alice"), 0644); err != nil {
		t.Fatal(err)
	}
	cdsLck := filepath.Join(filepath.Dir(aliceLayout), "layout.oa.cdslck")
	if err := os.WriteFile(cdsLck, []byte("user=alice"), 0644); err != nil {
		t.Fatal(err)
	}
	ciBlocked := eng.Checkin(ctx, wsAlice, "pll_analog/vco/layout", CheckinOptions{
		Message: "update vco layout",
		Owner:   "alice",
	})
	if ciBlocked == nil || !strings.Contains(ciBlocked.Error(), "layout.oa.cdslck") {
		t.Fatalf("expected checkin blocked by active cdslck, got: %v", ciBlocked)
	}

	_ = os.Remove(cdsLck)
	if err := eng.Checkin(ctx, wsAlice, "pll_analog/vco/layout", CheckinOptions{
		Message: "update vco layout",
		Owner:   "alice",
	}); err != nil {
		t.Fatalf("alice checkin failed: %v", err)
	}

	alicePostCIStat, _ := os.Stat(aliceLayout)
	if alicePostCIStat.Mode().Perm() != 0444 {
		t.Fatalf("expected 0444 restored after checkin, got %o", alicePostCIStat.Mode().Perm())
	}

	snapContent, _ := os.ReadFile(snapLayout)
	if string(snapContent) != "layout-v1" {
		t.Fatalf("cache snapshot mutated! got %q", string(snapContent))
	}

	hist, err := eng.History(ctx, wsAlice, "pll_analog/vco/layout", 10)
	if err != nil || len(hist) != 2 || hist[0].Message != "update vco layout" {
		t.Fatalf("unexpected cellview history: %+v, err=%v", hist, err)
	}
	diffOut, err := eng.Diff(ctx, wsAlice, "pll_analog/vco/layout", hist[1].SHA, hist[0].SHA)
	if err != nil || !strings.Contains(diffOut, "layout.oa") {
		t.Fatalf("unexpected diff stat output: %q, err=%v", diffOut, err)
	}

	if _, bobStaleErr := eng.Checkout(ctx, wsBob, "pll_analog/vco/layout", CheckoutOptions{Owner: "bob"}); bobStaleErr == nil || !strings.Contains(bobStaleErr.Error(), "stale workspace") {
		t.Fatalf("expected stale workspace block for Bob before update, got: %v", bobStaleErr)
	}

	stBobUpdated, err := eng.Update(ctx, wsBob)
	if err != nil {
		t.Fatalf("bob update failed: %v", err)
	}
	bobLayout := filepath.Join(wsBob, "ips/pll_core/oa/pll_analog/vco/layout/layout.oa")
	bobBytes, err := os.ReadFile(bobLayout)
	if err != nil {
		t.Fatal(err)
	}
	if string(bobBytes) != "layout-v2-by-alice" {
		t.Fatalf("expected Bob to get Alice's update, got %q", string(bobBytes))
	}

	if _, err := eng.Checkout(ctx, wsBob, "pll_analog/vco/layout", CheckoutOptions{Owner: "bob"}); err != nil {
		t.Fatalf("bob checkout after update failed: %v", err)
	}
	if err := os.WriteFile(bobLayout, []byte("abandoned-edit"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := eng.Cancel(ctx, wsBob, "pll_analog/vco/layout", "bob"); err != nil {
		t.Fatalf("bob cancel failed: %v", err)
	}
	bobReverted, _ := os.ReadFile(bobLayout)
	if string(bobReverted) != "layout-v2-by-alice" {
		t.Fatalf("expected reverted content after cancel, got %q", string(bobReverted))
	}
	bobPostCancelStat, _ := os.Stat(bobLayout)
	if bobPostCancelStat.Mode().Perm() != 0444 {
		t.Fatalf("expected 0444 after cancel, got %o", bobPostCancelStat.Mode().Perm())
	}

	deps, err := catClient.WhereUsed(ctx, "pll_core", "")
	if err != nil || len(deps) == 0 || deps[0].Project != "chip_top" {
		t.Fatalf("expected where-used to include chip_top, got %+v, err=%v", deps, err)
	}

	seal, sealPath, err := eng.Freeze(ctx, wsBob, "tapeout-rc1", "lead", "")
	if err != nil {
		t.Fatalf("freeze failed: %v", err)
	}
	if seal.BundleSHA256 == "" || len(seal.IPs) != 2 {
		t.Fatalf("unexpected freeze seal: %+v", seal)
	}
	vrep, err := eng.VerifyFreeze(wsBob, sealPath)
	if err != nil || !vrep.OK {
		t.Fatalf("expected freeze verify OK, got %+v, err=%v", vrep, err)
	}

	_ = os.Chmod(bobLayout, 0644)
	_ = os.WriteFile(bobLayout, []byte("tampered"), 0644)
	vrepTampered, err := eng.VerifyFreeze(wsBob, sealPath)
	if err != nil || vrepTampered.OK || len(vrepTampered.Mismatches) == 0 {
		t.Fatalf("expected freeze verify to detect tamper, got %+v", vrepTampered)
	}

	bomStr, err := eng.BOM(wsBob, "json")
	if err != nil {
		t.Fatal(err)
	}
	var parsedBOM manifest.BOM
	if err := json.Unmarshal([]byte(bomStr), &parsedBOM); err != nil {
		t.Fatal(err)
	}
	expectedHead := stBobUpdated.IPs["pll_core"].Commit
	foundPLL := false
	for _, entry := range parsedBOM.IPs {
		if entry.IP == "pll_core" {
			foundPLL = true
			if entry.Commit != expectedHead {
				t.Fatalf("BOM commit mismatch: %s != %s", entry.Commit, expectedHead)
			}
		}
	}
	if !foundPLL {
		t.Fatalf("pll_core missing from BOM")
	}
}

func TestBugfixRegressions(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	pllBare := createSeedRepo(t, tmp, "pll", map[string]string{
		"oa/pll_analog/vco/layout/master.tag":    "-- Master.tag\nlayout.oa\n",
		"oa/pll_analog/vco/layout/data.dm":       "dm-v1",
		"oa/pll_analog/vco/layout/layout.oa":     "layout-v1",
		"oa/pll_analog/vco/layout/prop.xx":       "old-prop",
		"oa/pll_analog/vco/schematic/master.tag": "-- Master.tag\nsch.oa\n",
		"oa/pll_analog/vco/schematic/sch.oa":     "sch-v1",
	}, "")

	store, err := server.OpenStore(filepath.Join(tmp, "castor.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	srv := httptest.NewServer(server.NewHandler(store, server.Config{AdminToken: "admin-secret"}))
	defer srv.Close()

	manifestPath := filepath.Join(tmp, "castor.yaml")
	m := &manifest.Manifest{
		Version: 1,
		Project: "chip_top",
		LockBackend: manifest.LockBackendConfig{
			Type: manifest.BackendServer,
			URL:  srv.URL,
		},
		Cache: manifest.CacheConfig{Dir: filepath.Join(tmp, "cache")},
		IPs: []manifest.IPSpec{
			{
				Name: "pll_core",
				Repo: pllBare,
				Ref:  "main",
				Mode: manifest.ModeEditable,
				Libraries: []manifest.LibrarySpec{
					{Name: "pll_analog", Path: "oa/pll_analog"},
				},
			},
		},
	}
	if err := manifest.SaveManifest(manifestPath, m); err != nil {
		t.Fatal(err)
	}

	eng := NewEngine()
	wsAlice := filepath.Join(tmp, "ws_alice")
	wsBob := filepath.Join(tmp, "ws_bob")

	stAlice, err := eng.Create(ctx, CreateOptions{ManifestPath: manifestPath, DestDir: wsAlice})
	if err != nil {
		t.Fatal(err)
	}
	stBob, err := eng.Create(ctx, CreateOptions{ManifestPath: manifestPath, DestDir: wsBob})
	if err != nil {
		t.Fatal(err)
	}
	runGitTestCmd(t, stAlice.IPs["pll_core"].WorkDir, "config", "user.name", "alice")
	runGitTestCmd(t, stAlice.IPs["pll_core"].WorkDir, "config", "user.email", "alice@example.com")
	runGitTestCmd(t, stBob.IPs["pll_core"].WorkDir, "config", "user.name", "bob")
	runGitTestCmd(t, stBob.IPs["pll_core"].WorkDir, "config", "user.email", "bob@example.com")

	if _, err := eng.Checkout(ctx, wsBob, "pll_analog/vco/schematic", CheckoutOptions{Owner: "bob"}); err != nil {
		t.Fatal(err)
	}
	_, allErr := eng.Checkout(ctx, wsAlice, "pll_analog/vco", CheckoutOptions{AllViews: true, Owner: "alice"})
	if !errors.Is(allErr, lock.ErrAlreadyLocked) {
		t.Fatalf("expected all-views checkout failure when schematic held by bob, got: %v", allErr)
	}
	locksAfterFail, err := eng.Locks(ctx, wsAlice)
	if err != nil {
		t.Fatal(err)
	}
	for _, lk := range locksAfterFail {
		if lk.Target == "pll_analog/vco/layout" {
			t.Fatalf("expected rollback of pll_analog/vco/layout lock on partial --all-views failure")
		}
	}
	aliceLayout := filepath.Join(wsAlice, "ips/pll_core/oa/pll_analog/vco/layout/layout.oa")
	if info, _ := os.Stat(aliceLayout); info.Mode().Perm() != 0444 {
		t.Fatalf("expected 0444 restored after --all-views rollback, got %o", info.Mode().Perm())
	}

	if err := eng.Cancel(ctx, wsBob, "pll_analog/vco/schematic", "bob"); err != nil {
		t.Fatal(err)
	}

	if _, err := eng.Checkout(ctx, wsAlice, "pll_analog/vco/layout", CheckoutOptions{Owner: "alice"}); err != nil {
		t.Fatal(err)
	}
	wrongOwnerErr := eng.Checkin(ctx, wsAlice, "pll_analog/vco/layout", CheckinOptions{
		Message: "unauthorized checkin",
		Owner:   "mallory",
	})
	if !errors.Is(wrongOwnerErr, lock.ErrNotLockOwner) {
		t.Fatalf("expected ErrNotLockOwner before commit, got: %v", wrongOwnerErr)
	}

	aliceProp := filepath.Join(wsAlice, "ips/pll_core/oa/pll_analog/vco/layout/prop.xx")
	if err := os.Remove(aliceProp); err != nil {
		t.Fatal(err)
	}
	if err := eng.Checkin(ctx, wsAlice, "pll_analog/vco/layout", CheckinOptions{
		Message: "remove stale prop.xx",
		Owner:   "alice",
	}); err != nil {
		t.Fatalf("alice checkin with deleted file failed: %v", err)
	}

	bomAfterAlice, err := eng.BOM(wsAlice, "json")
	if err != nil {
		t.Fatal(err)
	}
	var parsedBOM manifest.BOM
	if err := json.Unmarshal([]byte(bomAfterAlice), &parsedBOM); err != nil {
		t.Fatal(err)
	}
	aliceHead := runGitTestCmd(t, stAlice.IPs["pll_core"].WorkDir, "rev-parse", "HEAD")
	if parsedBOM.IPs[0].Commit != aliceHead {
		t.Fatalf("expected BOM commit %s after alice checkin, got %s", aliceHead, parsedBOM.IPs[0].Commit)
	}

	if _, err := eng.Update(ctx, wsBob); err != nil {
		t.Fatal(err)
	}
	bobProp := filepath.Join(wsBob, "ips/pll_core/oa/pll_analog/vco/layout/prop.xx")
	if _, statErr := os.Stat(bobProp); !os.IsNotExist(statErr) {
		t.Fatalf("expected prop.xx deletion propagated to bob after update")
	}

	if _, err := eng.Checkout(ctx, wsAlice, "pll_analog/vco/layout", CheckoutOptions{Owner: "alice"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(aliceLayout, []byte("alice-concurrent-edit"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Checkout(ctx, wsBob, "pll_analog/vco/schematic", CheckoutOptions{Owner: "bob"}); err != nil {
		t.Fatal(err)
	}
	bobSch := filepath.Join(wsBob, "ips/pll_core/oa/pll_analog/vco/schematic/sch.oa")
	if err := os.WriteFile(bobSch, []byte("sch-v2-by-bob"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := eng.Checkin(ctx, wsBob, "pll_analog/vco/schematic", CheckinOptions{
		Message: "bob updates schematic",
		Owner:   "bob",
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := eng.Checkout(ctx, wsAlice, "pll_analog/vco/schematic", CheckoutOptions{Owner: "alice"}); err == nil {
		t.Fatalf("expected stale schematic checkout to fail before update")
	}
	if err := eng.Checkin(ctx, wsAlice, "pll_analog/vco/layout", CheckinOptions{
		Message: "alice concurrent checkin with autostash",
		Owner:   "alice",
	}); err != nil {
		t.Fatalf("concurrent checkin with pull --rebase --autostash failed: %v", err)
	}
	if info, _ := os.Stat(filepath.Join(wsAlice, "ips/pll_core/oa/pll_analog/vco/schematic/sch.oa")); info.Mode().Perm() != 0444 {
		t.Fatalf("expected 0444 on pulled schematic after rebase checkin, got %o", info.Mode().Perm())
	}

	_ = os.Chmod(aliceLayout, 0644)
	_ = os.WriteFile(aliceLayout, []byte("uncommitted-dirty-file"), 0644)
	if _, _, freezeErr := eng.Freeze(ctx, wsAlice, "dirty-rc1", "lead", ""); freezeErr == nil || !strings.Contains(freezeErr.Error(), "uncommitted changes") {
		t.Fatalf("expected Freeze to reject uncommitted dirty tree, got: %v", freezeErr)
	}
}
