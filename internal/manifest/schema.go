package manifest

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	ModeEditable = "editable"
	ModeReadOnly = "readonly"

	BackendLFS    = "lfs"
	BackendLocal  = "local"
	BackendServer = "server"
)

type LockBackendConfig struct {
	Type       string `yaml:"type" json:"type"`
	URL        string `yaml:"url,omitempty" json:"url,omitempty"`
	Token      string `yaml:"token,omitempty" json:"token,omitempty"`
	LeadToken  string `yaml:"lead_token,omitempty" json:"lead_token,omitempty"`
	AdminToken string `yaml:"admin_token,omitempty" json:"admin_token,omitempty"`
	Path       string `yaml:"path,omitempty" json:"path,omitempty"`
}

type CacheConfig struct {
	Dir string `yaml:"dir,omitempty" json:"dir,omitempty"`
}

type LibrarySpec struct {
	Name string `yaml:"name" json:"name"`
	Path string `yaml:"path" json:"path"`
}

type IPSpec struct {
	Name        string        `yaml:"name" json:"name"`
	Repo        string        `yaml:"repo" json:"repo"`
	Ref         string        `yaml:"ref" json:"ref"`
	Mode        string        `yaml:"mode" json:"mode"`
	MinState    string        `yaml:"min_state,omitempty" json:"min_state,omitempty"`
	Submanifest string        `yaml:"submanifest,omitempty" json:"submanifest,omitempty"`
	Libraries   []LibrarySpec `yaml:"libraries" json:"libraries"`
}

type ConfigOverride struct {
	Ref      string `yaml:"ref,omitempty" json:"ref,omitempty"`
	Mode     string `yaml:"mode,omitempty" json:"mode,omitempty"`
	MinState string `yaml:"min_state,omitempty" json:"min_state,omitempty"`
}

type ConfigProfile struct {
	Description string                    `yaml:"description,omitempty" json:"description,omitempty"`
	Overrides   map[string]ConfigOverride `yaml:"overrides" json:"overrides"`
}

type Manifest struct {
	Version     int                      `yaml:"version" json:"version"`
	Project     string                   `yaml:"project" json:"project"`
	ActiveConfig string                  `yaml:"active_config,omitempty" json:"active_config,omitempty"`
	LockBackend LockBackendConfig        `yaml:"lock_backend" json:"lock_backend"`
	Cache       CacheConfig              `yaml:"cache,omitempty" json:"cache,omitempty"`
	CDSIncludes []string                 `yaml:"cds_includes,omitempty" json:"cds_includes,omitempty"`
	IPs         []IPSpec                 `yaml:"ips" json:"ips"`
	Configs     map[string]ConfigProfile `yaml:"configs,omitempty" json:"configs,omitempty"`
}

func (m *Manifest) ConfigNames() []string {
	names := make([]string, 0, len(m.Configs))
	for k := range m.Configs {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

func (m *Manifest) ApplyConfig(name string) (*Manifest, error) {
	if strings.TrimSpace(name) == "" {
		return m, nil
	}
	prof, ok := m.Configs[name]
	if !ok {
		return nil, fmt.Errorf("unknown configuration %q (available: %s)", name, strings.Join(m.ConfigNames(), ", "))
	}
	out := *m
	out.ActiveConfig = name
	out.IPs = make([]IPSpec, len(m.IPs))
	copy(out.IPs, m.IPs)
	for i := range out.IPs {
		ov, has := prof.Overrides[out.IPs[i].Name]
		if !has {
			continue
		}
		if ov.Ref != "" {
			out.IPs[i].Ref = ov.Ref
		}
		if ov.Mode != "" {
			out.IPs[i].Mode = ov.Mode
		}
		if ov.MinState != "" {
			out.IPs[i].MinState = ov.MinState
		}
	}
	if err := out.Validate(); err != nil {
		return nil, err
	}
	return &out, nil
}

type ResolvedIP struct {
	Name       string        `yaml:"name" json:"name"`
	Repo       string        `yaml:"repo" json:"repo"`
	Ref        string        `yaml:"ref" json:"ref"`
	Commit     string        `yaml:"commit" json:"commit"`
	Mode       string        `yaml:"mode" json:"mode"`
	MinState   string        `yaml:"min_state,omitempty" json:"min_state,omitempty"`
	ParentIP   string        `yaml:"parent_ip,omitempty" json:"parent_ip,omitempty"`
	Libraries  []LibrarySpec `yaml:"libraries" json:"libraries"`
}

type Lockfile struct {
	Version     int          `yaml:"version" json:"version"`
	Project     string       `yaml:"project" json:"project"`
	GeneratedAt time.Time    `yaml:"generated_at" json:"generated_at"`
	IPs         []ResolvedIP `yaml:"ips" json:"ips"`
}

func LoadManifest(path string) (*Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read manifest %s: %w", path, err)
	}
	var m Manifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse manifest %s: %w", path, err)
	}
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("invalid manifest %s: %w", path, err)
	}
	return &m, nil
}

func SaveManifest(path string, m *Manifest) error {
	if err := m.Validate(); err != nil {
		return err
	}
	data, err := yaml.Marshal(m)
	if err != nil {
		return fmt.Errorf("marshal manifest: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}

func LoadLockfile(path string) (*Lockfile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read lockfile %s: %w", path, err)
	}
	var lf Lockfile
	if err := yaml.Unmarshal(data, &lf); err != nil {
		return nil, fmt.Errorf("parse lockfile %s: %w", path, err)
	}
	return &lf, nil
}

func SaveLockfile(path string, lf *Lockfile) error {
	sorted := make([]ResolvedIP, len(lf.IPs))
	copy(sorted, lf.IPs)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Name < sorted[j].Name
	})
	out := *lf
	out.IPs = sorted
	data, err := yaml.Marshal(&out)
	if err != nil {
		return fmt.Errorf("marshal lockfile: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}

func (m *Manifest) Validate() error {
	if m.Version != 1 {
		return fmt.Errorf("unsupported manifest version %d (expected 1)", m.Version)
	}
	if strings.TrimSpace(m.Project) == "" {
		return fmt.Errorf("project name is required")
	}
	switch m.LockBackend.Type {
	case "", BackendLFS, BackendLocal, BackendServer:
	default:
		return fmt.Errorf("unsupported lock_backend.type %q", m.LockBackend.Type)
	}
	if m.LockBackend.Type == BackendServer && strings.TrimSpace(m.LockBackend.URL) == "" {
		return fmt.Errorf("lock_backend.url is required when type is server")
	}

	seenIPs := make(map[string]struct{}, len(m.IPs))
	seenLibs := make(map[string]string)

	for _, ip := range m.IPs {
		if strings.TrimSpace(ip.Name) == "" {
			return fmt.Errorf("ip name cannot be empty")
		}
		if _, dup := seenIPs[ip.Name]; dup {
			return fmt.Errorf("duplicate ip name %q", ip.Name)
		}
		seenIPs[ip.Name] = struct{}{}

		if strings.TrimSpace(ip.Repo) == "" {
			return fmt.Errorf("ip %q repo cannot be empty", ip.Name)
		}
		if strings.TrimSpace(ip.Ref) == "" {
			return fmt.Errorf("ip %q ref cannot be empty", ip.Name)
		}
		if ip.Mode != ModeEditable && ip.Mode != ModeReadOnly {
			return fmt.Errorf("ip %q has invalid mode %q (must be %q or %q)", ip.Name, ip.Mode, ModeEditable, ModeReadOnly)
		}
		for _, lib := range ip.Libraries {
			if strings.TrimSpace(lib.Name) == "" || strings.TrimSpace(lib.Path) == "" {
				return fmt.Errorf("ip %q has library with empty name or path", ip.Name)
			}
			if prevIP, dup := seenLibs[lib.Name]; dup {
				return fmt.Errorf("duplicate library name %q in ips %q and %q", lib.Name, prevIP, ip.Name)
			}
			seenLibs[lib.Name] = ip.Name
		}
	}
	return nil
}
