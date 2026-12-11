package workspace

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/castor-eda/castor/internal/manifest"
)

type CheckoutRecord struct {
	Target      string    `json:"target"`
	IP          string    `json:"ip"`
	Repo        string    `json:"repo"`
	RepoRelDir  string    `json:"repo_rel_dir"`
	Anchor      string    `json:"anchor"`
	LockID      string    `json:"lock_id"`
	Owner       string    `json:"owner"`
	CheckedOutAt time.Time `json:"checked_out_at"`
}

type IPState struct {
	Name        string                 `json:"name"`
	Repo        string                 `json:"repo"`
	Ref         string                 `json:"ref"`
	Commit      string                 `json:"commit"`
	Mode        string                 `json:"mode"`
	WorkDir     string                 `json:"work_dir"`
	SnapshotDir string                 `json:"snapshot_dir"`
	Libraries   []manifest.LibrarySpec `json:"libraries"`
}

type State struct {
	Project     string                    `json:"project"`
	Manifest    string                    `json:"manifest"`
	CacheDir    string                    `json:"cache_dir"`
	LockBackend manifest.LockBackendConfig `json:"lock_backend"`
	CDSIncludes []string                  `json:"cds_includes,omitempty"`
	IPs         map[string]IPState        `json:"ips"`
	Checkouts   map[string]CheckoutRecord `json:"checkouts"`
}

func StatePath(wsDir string) string {
	return filepath.Join(wsDir, ".castor", "state.json")
}

func LoadState(wsDir string) (*State, error) {
	path := StatePath(wsDir)
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read workspace state %s: %w", path, err)
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("parse workspace state: %w", err)
	}
	if st.IPs == nil {
		st.IPs = make(map[string]IPState)
	}
	if st.Checkouts == nil {
		st.Checkouts = make(map[string]CheckoutRecord)
	}
	return &st, nil
}

func SaveState(wsDir string, st *State) error {
	path := StatePath(wsDir)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func FindWorkspaceRoot(startDir string) (string, error) {
	dir, err := filepath.Abs(startDir)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(StatePath(dir)); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("not inside a castor workspace (missing .castor/state.json)")
		}
		dir = parent
	}
}
