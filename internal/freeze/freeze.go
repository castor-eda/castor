package freeze

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/castor-eda/castor/internal/cellview"
	"github.com/castor-eda/castor/internal/manifest"
)

type IPSeal struct {
	Name       string                 `json:"name"`
	Repo       string                 `json:"repo"`
	Ref        string                 `json:"ref"`
	Commit     string                 `json:"commit"`
	Mode       string                 `json:"mode"`
	Libraries  []manifest.LibrarySpec `json:"libraries"`
	FileCount  int                    `json:"file_count"`
	TreeSHA256 string                 `json:"tree_sha256"`
	Files      map[string]string      `json:"files"`
}

type Seal struct {
	Version      int       `json:"version"`
	Name         string    `json:"name"`
	Project      string    `json:"project"`
	CreatedAt    time.Time `json:"created_at"`
	CreatedBy    string    `json:"created_by"`
	BundleSHA256 string    `json:"bundle_sha256"`
	IPs          []IPSeal  `json:"ips"`
}

type VerifyReport struct {
	OK              bool     `json:"ok"`
	SealName        string   `json:"seal_name"`
	BundleHashMatch bool     `json:"bundle_hash_match"`
	Mismatches      []string `json:"mismatches,omitempty"`
}

func HashDir(rootDir string) (int, string, map[string]string, error) {
	files := make(map[string]string)
	var keys []string

	err := filepath.WalkDir(rootDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path != rootDir && (d.Name() == ".git" || cellview.IsIgnoredDir(d.Name())) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 || cellview.IsIgnoredFile(d.Name()) {
			return nil
		}
		rel, err := filepath.Rel(rootDir, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		sum, err := hashFile(path)
		if err != nil {
			return err
		}
		files[relSlash] = sum
		keys = append(keys, relSlash)
		return nil
	})
	if err != nil {
		return 0, "", nil, err
	}

	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		fmt.Fprintf(h, "%s:%s\n", k, files[k])
	}
	return len(keys), hex.EncodeToString(h.Sum(nil)), files, nil
}

func ComputeBundleHash(ips []IPSeal) string {
	sorted := make([]IPSeal, len(ips))
	copy(sorted, ips)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Name < sorted[j].Name
	})
	h := sha256.New()
	for _, ip := range sorted {
		fmt.Fprintf(h, "%s|%s|%s|%s\n", ip.Name, ip.Repo, ip.Commit, ip.TreeSHA256)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func SaveSeal(path string, seal *Seal) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(seal, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0644)
}

func LoadSeal(path string) (*Seal, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read freeze seal %s: %w", path, err)
	}
	var s Seal
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("parse freeze seal %s: %w", path, err)
	}
	return &s, nil
}

func VerifySeal(seal *Seal, ipDirs map[string]string) VerifyReport {
	rep := VerifyReport{
		OK:              true,
		SealName:        seal.Name,
		BundleHashMatch: ComputeBundleHash(seal.IPs) == seal.BundleSHA256,
	}
	if !rep.BundleHashMatch {
		rep.OK = false
		rep.Mismatches = append(rep.Mismatches, "bundle_sha256 mismatch: seal file was modified")
	}

	for _, ip := range seal.IPs {
		dir, ok := ipDirs[ip.Name]
		if !ok {
			rep.OK = false
			rep.Mismatches = append(rep.Mismatches, fmt.Sprintf("ip %s missing from workspace", ip.Name))
			continue
		}
		_, treeHash, actualFiles, err := HashDir(dir)
		if err != nil {
			rep.OK = false
			rep.Mismatches = append(rep.Mismatches, fmt.Sprintf("ip %s hash error: %v", ip.Name, err))
			continue
		}
		if treeHash == ip.TreeSHA256 {
			continue
		}
		rep.OK = false
		for rel, expected := range ip.Files {
			actual, exists := actualFiles[rel]
			if !exists {
				rep.Mismatches = append(rep.Mismatches, fmt.Sprintf("%s/%s: missing", ip.Name, rel))
			} else if actual != expected {
				rep.Mismatches = append(rep.Mismatches, fmt.Sprintf("%s/%s: sha256 mismatch", ip.Name, rel))
			}
		}
		for rel := range actualFiles {
			if _, expected := ip.Files[rel]; !expected {
				rep.Mismatches = append(rep.Mismatches, fmt.Sprintf("%s/%s: unexpected file", ip.Name, rel))
			}
		}
	}

	sort.Strings(rep.Mismatches)
	if len(rep.Mismatches) > 0 && strings.TrimSpace(rep.Mismatches[0]) != "" {
		rep.OK = false
	}
	return rep
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
