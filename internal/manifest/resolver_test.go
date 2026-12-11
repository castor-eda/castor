package manifest

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeMaterializer struct {
	commits map[string]string
	dirs    map[string]string
}

func (f *fakeMaterializer) ResolveAndFetch(_ context.Context, repo, ref string) (string, string, error) {
	key := repo + "@" + ref
	commit, ok := f.commits[key]
	if !ok {
		return "", "", errors.New("not found: " + key)
	}
	return commit, f.dirs[key], nil
}

func TestResolveNestedDAGAndBOM(t *testing.T) {
	tmp := t.TempDir()
	pllSnap := filepath.Join(tmp, "pll_snap")
	adcSnap := filepath.Join(tmp, "adc_snap")
	pdkSnap := filepath.Join(tmp, "pdk_snap")

	for _, d := range []string{pllSnap, adcSnap, pdkSnap} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}

	subYAML := `version: 1
project: pll_core
lock_backend:
  type: local
ips:
  - name: pdk_base
    repo: https://example.com/pdk.git
    ref: v1.0.0
    mode: readonly
    libraries:
      - name: pdk_devices
        path: libs/pdk_devices
`
	if err := os.WriteFile(filepath.Join(pllSnap, "castor.yaml"), []byte(subYAML), 0644); err != nil {
		t.Fatal(err)
	}

	root := &Manifest{
		Version:     1,
		Project:     "chip_top",
		LockBackend: LockBackendConfig{Type: BackendLocal},
		IPs: []IPSpec{
			{
				Name: "pll_core",
				Repo: "https://example.com/pll.git",
				Ref:  "main",
				Mode: ModeEditable,
				Libraries: []LibrarySpec{
					{Name: "pll_analog", Path: "oa/pll_analog"},
				},
			},
			{
				Name: "adc_core",
				Repo: "https://example.com/adc.git",
				Ref:  "v2.1.0",
				Mode: ModeReadOnly,
				Libraries: []LibrarySpec{
					{Name: "adc_analog", Path: "oa/adc_analog"},
				},
			},
		},
	}

	mat := &fakeMaterializer{
		commits: map[string]string{
			"https://example.com/pll.git@main":   "1111111111111111111111111111111111111111",
			"https://example.com/adc.git@v2.1.0": "2222222222222222222222222222222222222222",
			"https://example.com/pdk.git@v1.0.0": "3333333333333333333333333333333333333333",
		},
		dirs: map[string]string{
			"https://example.com/pll.git@main":   pllSnap,
			"https://example.com/adc.git@v2.1.0": adcSnap,
			"https://example.com/pdk.git@v1.0.0": pdkSnap,
		},
	}

	lf, err := NewResolver(mat).Resolve(context.Background(), root)
	if err != nil {
		t.Fatalf("resolve failed: %v", err)
	}
	if len(lf.IPs) != 3 {
		t.Fatalf("expected 3 resolved IPs, got %d", len(lf.IPs))
	}

	md, err := FormatBOM(lf, "md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(md, "pdk_base") || !strings.Contains(md, "333333333333") {
		t.Fatalf("unexpected BOM output:\n%s", md)
	}
}

func TestResolveCycleDetection(t *testing.T) {
	tmp := t.TempDir()
	aSnap := filepath.Join(tmp, "a")
	bSnap := filepath.Join(tmp, "b")
	_ = os.MkdirAll(aSnap, 0755)
	_ = os.MkdirAll(bSnap, 0755)

	_ = os.WriteFile(filepath.Join(aSnap, "castor.yaml"), []byte(`version: 1
project: ip_a
lock_backend:
  type: local
ips:
  - name: ip_b
    repo: https://example.com/b.git
    ref: main
    mode: editable
    libraries: []
`), 0644)

	_ = os.WriteFile(filepath.Join(bSnap, "castor.yaml"), []byte(`version: 1
project: ip_b
lock_backend:
  type: local
ips:
  - name: ip_a
    repo: https://example.com/a.git
    ref: main
    mode: editable
    libraries: []
`), 0644)

	root := &Manifest{
		Version:     1,
		Project:     "top",
		LockBackend: LockBackendConfig{Type: BackendLocal},
		IPs: []IPSpec{
			{Name: "ip_a", Repo: "https://example.com/a.git", Ref: "main", Mode: ModeEditable},
		},
	}

	mat := &fakeMaterializer{
		commits: map[string]string{
			"https://example.com/a.git@main": "aaaa",
			"https://example.com/b.git@main": "bbbb",
		},
		dirs: map[string]string{
			"https://example.com/a.git@main": aSnap,
			"https://example.com/b.git@main": bSnap,
		},
	}

	_, err := NewResolver(mat).Resolve(context.Background(), root)
	if !errors.Is(err, ErrCyclicDependency) {
		t.Fatalf("expected ErrCyclicDependency, got: %v", err)
	}
}

func TestResolveVersionConflict(t *testing.T) {
	tmp := t.TempDir()
	aSnap := filepath.Join(tmp, "a")
	pdkV1 := filepath.Join(tmp, "pdk1")
	pdkV2 := filepath.Join(tmp, "pdk2")
	for _, d := range []string{aSnap, pdkV1, pdkV2} {
		_ = os.MkdirAll(d, 0755)
	}

	_ = os.WriteFile(filepath.Join(aSnap, "castor.yaml"), []byte(`version: 1
project: ip_a
lock_backend:
  type: local
ips:
  - name: pdk
    repo: https://example.com/pdk.git
    ref: v2.0.0
    mode: readonly
    libraries: []
`), 0644)

	root := &Manifest{
		Version:     1,
		Project:     "top",
		LockBackend: LockBackendConfig{Type: BackendLocal},
		IPs: []IPSpec{
			{Name: "pdk", Repo: "https://example.com/pdk.git", Ref: "v1.0.0", Mode: ModeReadOnly},
			{Name: "ip_a", Repo: "https://example.com/a.git", Ref: "main", Mode: ModeEditable},
		},
	}

	mat := &fakeMaterializer{
		commits: map[string]string{
			"https://example.com/pdk.git@v1.0.0": "1111",
			"https://example.com/pdk.git@v2.0.0": "2222",
			"https://example.com/a.git@main":     "aaaa",
		},
		dirs: map[string]string{
			"https://example.com/pdk.git@v1.0.0": pdkV1,
			"https://example.com/pdk.git@v2.0.0": pdkV2,
			"https://example.com/a.git@main":     aSnap,
		},
	}

	_, err := NewResolver(mat).Resolve(context.Background(), root)
	if !errors.Is(err, ErrVersionConflict) {
		t.Fatalf("expected ErrVersionConflict, got: %v", err)
	}
}
