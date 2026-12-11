package cellview

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type ActiveLockFile struct {
	Path string `json:"path"`
	Name string `json:"name"`
	Info string `json:"info,omitempty"`
}

var ignoredDirNames = map[string]bool{
	"drcRunDir":  true,
	"lvsRunDir":  true,
	"netlist":    true,
	"psf":        true,
	"runObj":     true,
	"simulation": true,
	"svdb":       true,
}

func IsIgnoredDir(name string) bool {
	lower := strings.ToLower(name)
	if ignoredDirNames[name] ||
		strings.HasSuffix(name, "_run") ||
		strings.HasPrefix(lower, "qrc") ||
		strings.HasPrefix(lower, "calibre") ||
		strings.HasPrefix(lower, "pex") ||
		strings.HasPrefix(name, ".") {
		return true
	}
	return false
}

func IsIgnoredFile(name string) bool {
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, ".cdslck"):
		return true
	case strings.HasSuffix(lower, ".slk"), strings.HasSuffix(lower, ".lck"):
		return true
	case strings.HasSuffix(lower, ".oa-"):
		return true
	case strings.HasSuffix(lower, ".log"), strings.Contains(lower, ".log."):
		return true
	case strings.HasPrefix(lower, "panic"):
		return true
	case strings.HasPrefix(lower, "cds.log"), strings.HasPrefix(lower, "ccurt.log"), strings.HasPrefix(lower, "si.log"), strings.HasPrefix(lower, "libmanager.log"):
		return true
	case strings.HasPrefix(lower, "thumbnail") && (strings.HasSuffix(lower, ".png") || strings.HasSuffix(lower, ".jpg")):
		return true
	case lower == "input.scs" || lower == ".cdsenv" || lower == ".cdsinitdata" || lower == ".ds_store":
		return true
	case strings.HasPrefix(lower, ".castor"):
		return true
	}
	return false
}

var whitespaceCollapse = regexp.MustCompile(`\s+`)

func FindActiveCdsLocks(dir string) ([]ActiveLockFile, error) {
	var found []ActiveLockFile
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path != dir && IsIgnoredDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		lower := strings.ToLower(d.Name())
		if strings.Contains(lower, ".cdslck") || strings.HasSuffix(lower, ".slk") {
			info := ""
			if raw, readErr := os.ReadFile(path); readErr == nil {
				line := strings.TrimSpace(string(raw))
				if len(line) > 160 {
					line = line[:160]
				}
				info = whitespaceCollapse.ReplaceAllString(line, " ")
			}
			found = append(found, ActiveLockFile{
				Path: path,
				Name: d.Name(),
				Info: info,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(found, func(i, j int) bool {
		return found[i].Path < found[j].Path
	})
	return found, nil
}

func DefaultGitIgnore() string {
	return strings.Join([]string{
		"*.cdslck",
		"*.cdslck.*",
		"*.sLK",
		"*.lck",
		"*.oa-",
		"*.log",
		"*.log.*",
		"cds.log*",
		"CDS.log*",
		"ccurt.log*",
		"libManager.log*",
		"panic*",
		"si.log*",
		"thumbnail*.png",
		"thumbnail*.jpg",
		"input.scs",
		"netlist/",
		"svdb/",
		"psf/",
		"runObj/",
		"simulation/",
		"*_run/",
		"lvsRunDir/",
		"drcRunDir/",
		"qrc*/",
		"calibre*/",
		"pex*/",
		".cdsenv",
		".cdsinitData",
		".DS_Store",
		".castor/",
		"cds.lib",
		"castor.lock",
		"castor-freeze-*.json",
		"",
	}, "\n")
}

func DefaultGitAttributes() string {
	return strings.Join([]string{
		"*.oa filter=lfs diff=lfs merge=lfs -text lockable",
		"*.gds filter=lfs diff=lfs merge=lfs -text lockable",
		"*.oas filter=lfs diff=lfs merge=lfs -text lockable",
		"tech.db filter=lfs diff=lfs merge=lfs -text lockable",
		"",
	}, "\n")
}
