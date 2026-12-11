package cellview

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type Format string

const (
	FormatOA     Format = "oa"
	FormatXschem Format = "xschem"
	FormatLayout Format = "layout"
	FormatOther  Format = "other"
)

type CellView struct {
	Library    string   `json:"library"`
	Cell       string   `json:"cell"`
	View       string   `json:"view"`
	Format     Format   `json:"format"`
	Dir        string   `json:"dir"`
	RepoRelDir string   `json:"repo_rel_dir"`
	Anchor     string   `json:"anchor"`
	Files      []string `json:"files"`
}

func (c CellView) Target() string {
	return c.Library + "/" + c.Cell + "/" + c.View
}

func ParseTarget(target string) (lib, cell, view string, err error) {
	clean := strings.Trim(strings.TrimSpace(target), "/")
	parts := strings.Split(clean, "/")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return "", "", "", fmt.Errorf("invalid cellview target %q (expected <lib>/<cell>/<view>)", target)
	}
	return parts[0], parts[1], parts[2], nil
}

func InspectCellViewDir(libName, cellName, viewName, absDir, repoRelDir string) (*CellView, error) {
	entries, err := os.ReadDir(absDir)
	if err != nil {
		return nil, fmt.Errorf("read cellview dir %s: %w", absDir, err)
	}

	var tracked []string
	var oaFiles []string
	var hasMasterTag, hasDataDM bool
	var format Format

	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if IsIgnoredFile(name) {
			continue
		}
		tracked = append(tracked, name)
		lower := strings.ToLower(name)
		switch {
		case name == "master.tag":
			hasMasterTag = true
		case name == "data.dm":
			hasDataDM = true
		case strings.HasSuffix(lower, ".oa"):
			oaFiles = append(oaFiles, name)
		case strings.HasSuffix(lower, ".sch") || strings.HasSuffix(lower, ".sym"):
			if format == "" {
				format = FormatXschem
			}
		case strings.HasSuffix(lower, ".mag") || strings.HasSuffix(lower, ".gds") || strings.HasSuffix(lower, ".oas"):
			if format == "" {
				format = FormatLayout
			}
		}
	}

	sort.Strings(tracked)
	sort.Strings(oaFiles)

	if hasMasterTag || hasDataDM || len(oaFiles) > 0 {
		format = FormatOA
	} else if format == "" {
		format = FormatOther
	}

	anchor := ""
	switch {
	case hasMasterTag:
		anchor = "master.tag"
	case hasDataDM:
		anchor = "data.dm"
	case len(oaFiles) > 0:
		anchor = oaFiles[0]
	case len(tracked) > 0:
		anchor = tracked[0]
	default:
		return nil, fmt.Errorf("cellview %s/%s/%s contains no tracked files", libName, cellName, viewName)
	}

	return &CellView{
		Library:    libName,
		Cell:       cellName,
		View:       viewName,
		Format:     format,
		Dir:        absDir,
		RepoRelDir: filepath.ToSlash(repoRelDir),
		Anchor:     filepath.ToSlash(filepath.Join(repoRelDir, anchor)),
		Files:      tracked,
	}, nil
}

func ScanLibrary(libName, absLibDir, repoRelLibDir string) ([]CellView, error) {
	cellEntries, err := os.ReadDir(absLibDir)
	if err != nil {
		return nil, fmt.Errorf("read library dir %s: %w", absLibDir, err)
	}

	var result []CellView
	for _, ce := range cellEntries {
		if !ce.IsDir() || strings.HasPrefix(ce.Name(), ".") {
			continue
		}
		cellName := ce.Name()
		cellDir := filepath.Join(absLibDir, cellName)
		viewEntries, err := os.ReadDir(cellDir)
		if err != nil {
			continue
		}
		for _, ve := range viewEntries {
			if !ve.IsDir() || strings.HasPrefix(ve.Name(), ".") {
				continue
			}
			viewName := ve.Name()
			viewDir := filepath.Join(cellDir, viewName)
			relDir := filepath.Join(repoRelLibDir, cellName, viewName)
			cv, err := InspectCellViewDir(libName, cellName, viewName, viewDir, relDir)
			if err != nil {
				continue
			}
			result = append(result, *cv)
		}
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].Target() < result[j].Target()
	})
	return result, nil
}
