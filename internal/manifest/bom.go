package manifest

import (
	"encoding/json"
	"fmt"
	"strings"
)

type BOMEntry struct {
	IP        string   `json:"ip"`
	Repo      string   `json:"repo"`
	Ref       string   `json:"ref"`
	Commit    string   `json:"commit"`
	Mode      string   `json:"mode"`
	ParentIP  string   `json:"parent_ip,omitempty"`
	Libraries []string `json:"libraries"`
}

type BOM struct {
	Project     string     `json:"project"`
	GeneratedAt string     `json:"generated_at"`
	IPs         []BOMEntry `json:"ips"`
}

func BuildBOM(lf *Lockfile) *BOM {
	entries := make([]BOMEntry, 0, len(lf.IPs))
	for _, ip := range lf.IPs {
		libs := make([]string, 0, len(ip.Libraries))
		for _, lib := range ip.Libraries {
			libs = append(libs, lib.Name)
		}
		entries = append(entries, BOMEntry{
			IP:        ip.Name,
			Repo:      ip.Repo,
			Ref:       ip.Ref,
			Commit:    ip.Commit,
			Mode:      ip.Mode,
			ParentIP:  ip.ParentIP,
			Libraries: libs,
		})
	}
	return &BOM{
		Project:     lf.Project,
		GeneratedAt: lf.GeneratedAt.UTC().Format("2006-01-02T15:04:05Z"),
		IPs:         entries,
	}
}

func FormatBOM(lf *Lockfile, format string) (string, error) {
	b := BuildBOM(lf)
	switch strings.ToLower(format) {
	case "", "md", "markdown":
		var sb strings.Builder
		fmt.Fprintf(&sb, "# Tapeout Bill of Materials: %s\n\n", b.Project)
		fmt.Fprintf(&sb, "Generated: %s\n\n", b.GeneratedAt)
		sb.WriteString("| IP | Ref | Commit | Mode | Libraries | Repo |\n")
		sb.WriteString("| :--- | :--- | :--- | :--- | :--- | :--- |\n")
		for _, e := range b.IPs {
			shortSHA := e.Commit
			if len(shortSHA) > 12 {
				shortSHA = shortSHA[:12]
			}
			fmt.Fprintf(&sb, "| %s | %s | `%s` | %s | %s | %s |\n",
				e.IP,
				e.Ref,
				shortSHA,
				e.Mode,
				strings.Join(e.Libraries, ", "),
				e.Repo,
			)
		}
		return sb.String(), nil
	case "json":
		raw, err := json.MarshalIndent(b, "", "  ")
		if err != nil {
			return "", err
		}
		return string(raw) + "\n", nil
	default:
		return "", fmt.Errorf("unsupported BOM format %q (expected md or json)", format)
	}
}
