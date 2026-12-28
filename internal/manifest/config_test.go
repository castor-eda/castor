package manifest

import "testing"

func TestApplyConfigProfile(t *testing.T) {
	m := &Manifest{
		Version: 1,
		Project: "chip_top",
		IPs: []IPSpec{
			{Name: "pll_core", Repo: "https://git.example.com/pll.git", Ref: "main", Mode: ModeEditable, Libraries: []LibrarySpec{{Name: "pll", Path: "oa/pll"}}},
			{Name: "adc_core", Repo: "https://git.example.com/adc.git", Ref: "v1.0.0", Mode: ModeReadOnly, Libraries: []LibrarySpec{{Name: "adc", Path: "oa/adc"}}},
		},
		Configs: map[string]ConfigProfile{
			"tapeout_rc2": {
				Description: "Frozen tapeout candidate",
				Overrides: map[string]ConfigOverride{
					"pll_core": {Ref: "v1.4.0", Mode: ModeReadOnly, MinState: "FROZEN"},
				},
			},
		},
	}

	applied, err := m.ApplyConfig("tapeout_rc2")
	if err != nil {
		t.Fatalf("ApplyConfig failed: %v", err)
	}
	if applied.ActiveConfig != "tapeout_rc2" {
		t.Fatalf("expected active_config tapeout_rc2, got %q", applied.ActiveConfig)
	}
	if applied.IPs[0].Ref != "v1.4.0" || applied.IPs[0].Mode != ModeReadOnly || applied.IPs[0].MinState != "FROZEN" {
		t.Fatalf("unexpected override result: %+v", applied.IPs[0])
	}
	if m.IPs[0].Ref != "main" {
		t.Fatalf("original manifest mutated")
	}
	if _, err := m.ApplyConfig("missing"); err == nil {
		t.Fatalf("expected error for unknown config")
	}
}
