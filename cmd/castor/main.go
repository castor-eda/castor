package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/castor-eda/castor/internal/cache"
	"github.com/castor-eda/castor/internal/catalog"
	"github.com/castor-eda/castor/internal/git"
	"github.com/castor-eda/castor/internal/lock"
	"github.com/castor-eda/castor/internal/manifest"
	"github.com/castor-eda/castor/internal/workspace"
	"github.com/spf13/cobra"
)

var version = "3.0.0"

type jsonEnvelope struct {
	OK    bool   `json:"ok"`
	Data  any    `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
}

type appConfig struct {
	jsonOut bool
	wsDir   string
	owner   string
}

func main() {
	cfg := &appConfig{}
	eng := workspace.NewEngine()

	root := &cobra.Command{
		Use:           "castor",
		Short:         "Open-source IC design data and IP lifecycle management",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().BoolVar(&cfg.jsonOut, "json", false, "output machine-readable JSON")
	root.PersistentFlags().StringVarP(&cfg.wsDir, "workspace", "w", "", "workspace root directory (defaults to searching upwards)")
	root.PersistentFlags().StringVar(&cfg.owner, "owner", "", "override actor identity")

	root.AddCommand(
		cmdInit(cfg, eng),
		cmdWorkspace(cfg, eng),
		cmdCheckout(cfg, eng),
		cmdCheckin(cfg, eng),
		cmdCancel(cfg, eng),
		cmdStatus(cfg, eng),
		cmdLocks(cfg, eng),
		cmdHistory(cfg, eng),
		cmdDiff(cfg, eng),
		cmdCatalog(cfg, eng),
		cmdWhereUsed(cfg, eng),
		cmdRelease(cfg, eng),
		cmdBOM(cfg, eng),
		cmdCache(cfg),
		cmdConfig(cfg, eng),
		cmdUI(cfg, eng),
		cmdDoctor(cfg, eng),
		cmdVersion(cfg),
	)

	if err := root.Execute(); err != nil {
		if cfg.jsonOut {
			printJSON(jsonEnvelope{OK: false, Error: err.Error()})
		} else {
			fmt.Fprintln(os.Stderr, "error:", err)
		}
		os.Exit(1)
	}
}

func resolveWS(cfg *appConfig) (string, error) {
	start := cfg.wsDir
	if start == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		start = cwd
	}
	return workspace.FindWorkspaceRoot(start)
}

func printJSON(v any) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func succeed(cfg *appConfig, data any, human string) {
	if cfg.jsonOut {
		printJSON(jsonEnvelope{OK: true, Data: data})
		return
	}
	if human != "" {
		fmt.Println(human)
	}
}

func cmdInit(cfg *appConfig, eng *workspace.Engine) *cobra.Command {
	var project, backend, dir string
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Initialize castor.yaml, .gitignore, and .gitattributes in a repo",
		RunE: func(_ *cobra.Command, _ []string) error {
			if dir == "" {
				cwd, err := os.Getwd()
				if err != nil {
					return err
				}
				dir = cwd
			}
			if err := eng.InitRepo(dir, project, backend); err != nil {
				return err
			}
			succeed(cfg, map[string]string{"dir": dir, "backend": backend}, fmt.Sprintf("Initialized Castor repository in %s", dir))
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project name")
	cmd.Flags().StringVar(&backend, "backend", "lfs", "lock backend (lfs, server, local)")
	cmd.Flags().StringVar(&dir, "dir", "", "target repository directory")
	return cmd
}

func cmdWorkspace(cfg *appConfig, eng *workspace.Engine) *cobra.Command {
	wsCmd := &cobra.Command{
		Use:     "ws",
		Aliases: []string{"workspace"},
		Short:   "Manage design workspaces",
	}

	var manifestPath, cacheDir string
	createCmd := &cobra.Command{
		Use:   "create [dest-dir]",
		Short: "Create a new workspace from a castor.yaml manifest",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dest := ""
			if len(args) == 1 {
				dest = args[0]
			}
			st, err := eng.Create(cmd.Context(), workspace.CreateOptions{
				ManifestPath: manifestPath,
				DestDir:      dest,
				CacheDir:     cacheDir,
			})
			if err != nil {
				return err
			}
			succeed(cfg, st, fmt.Sprintf("Created workspace for %s (%d IPs)", st.Project, len(st.IPs)))
			return nil
		},
	}
	createCmd.Flags().StringVarP(&manifestPath, "manifest", "m", "castor.yaml", "path to castor.yaml")
	createCmd.Flags().StringVar(&cacheDir, "cache-dir", "", "override cache directory")

	updateCmd := &cobra.Command{
		Use:   "update",
		Short: "Sync workspace IPs and refresh read-only cache links",
		RunE: func(cmd *cobra.Command, _ []string) error {
			wsDir, err := resolveWS(cfg)
			if err != nil {
				return err
			}
			st, err := eng.Update(cmd.Context(), wsDir)
			if err != nil {
				return err
			}
			succeed(cfg, st, fmt.Sprintf("Updated workspace %s (%d IPs)", st.Project, len(st.IPs)))
			return nil
		},
	}

	wsCmd.AddCommand(createCmd, updateCmd)
	return wsCmd
}

func cmdCheckout(cfg *appConfig, eng *workspace.Engine) *cobra.Command {
	var allViews bool
	var ttl time.Duration
	cmd := &cobra.Command{
		Use:     "co <lib>/<cell>/<view>",
		Aliases: []string{"checkout"},
		Short:   "Lock and check out a cellview for editing",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			wsDir, err := resolveWS(cfg)
			if err != nil {
				return err
			}
			recs, err := eng.Checkout(cmd.Context(), wsDir, args[0], workspace.CheckoutOptions{
				AllViews: allViews,
				Owner:    cfg.owner,
				TTL:      ttl,
			})
			if err != nil {
				return err
			}
			targets := make([]string, 0, len(recs))
			for _, r := range recs {
				targets = append(targets, r.Target)
			}
			succeed(cfg, recs, fmt.Sprintf("Checked out: %s", strings.Join(targets, ", ")))
			return nil
		},
	}
	cmd.Flags().BoolVar(&allViews, "all-views", false, "check out all views under <lib>/<cell>")
	cmd.Flags().DurationVar(&ttl, "ttl", 0, "optional lock TTL (e.g. 8h, 24h) supported by castord")
	return cmd
}

func cmdCheckin(cfg *appConfig, eng *workspace.Engine) *cobra.Command {
	var msg string
	var force bool
	cmd := &cobra.Command{
		Use:     "ci <lib>/<cell>/<view>",
		Aliases: []string{"checkin"},
		Short:   "Commit, push, and release lock on a checked-out cellview",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			wsDir, err := resolveWS(cfg)
			if err != nil {
				return err
			}
			if err := eng.Checkin(cmd.Context(), wsDir, args[0], workspace.CheckinOptions{
				Message: msg,
				Force:   force,
				Owner:   cfg.owner,
			}); err != nil {
				return err
			}
			succeed(cfg, map[string]string{"target": args[0]}, fmt.Sprintf("Checked in %s", args[0]))
			return nil
		},
	}
	cmd.Flags().StringVarP(&msg, "message", "m", "", "commit message")
	cmd.Flags().BoolVar(&force, "force", false, "ignore active .cdslck warnings or force unlock")
	return cmd
}

func cmdCancel(cfg *appConfig, eng *workspace.Engine) *cobra.Command {
	return &cobra.Command{
		Use:   "cancel <lib>/<cell>/<view>",
		Short: "Discard local changes, restore read-only state, and release lock",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			wsDir, err := resolveWS(cfg)
			if err != nil {
				return err
			}
			if err := eng.Cancel(cmd.Context(), wsDir, args[0], cfg.owner); err != nil {
				return err
			}
			succeed(cfg, map[string]string{"target": args[0]}, fmt.Sprintf("Canceled checkout for %s", args[0]))
			return nil
		},
	}
}

func cmdStatus(cfg *appConfig, eng *workspace.Engine) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show workspace IPs and local checkouts",
		RunE: func(_ *cobra.Command, _ []string) error {
			wsDir, err := resolveWS(cfg)
			if err != nil {
				return err
			}
			rep, err := eng.Status(wsDir)
			if err != nil {
				return err
			}
			if cfg.jsonOut {
				printJSON(jsonEnvelope{OK: true, Data: rep})
				return nil
			}
			fmt.Printf("Project: %s (%s)\n", rep.Project, rep.Workspace)
			fmt.Println("IPs:")
			for _, ip := range rep.IPs {
				sha := ip.Commit
				if len(sha) > 10 {
					sha = sha[:10]
				}
				fmt.Printf("  - %-16s %-8s %s (%s)\n", ip.Name, ip.Mode, ip.Ref, sha)
			}
			fmt.Println("Checked out:")
			if len(rep.Checkouts) == 0 {
				fmt.Println("  (none)")
			}
			for _, co := range rep.Checkouts {
				fmt.Printf("  - %s (owner=%s)\n", co.Target, co.Owner)
			}
			if len(rep.ActiveCdsLocks) > 0 {
				fmt.Println("Active OpenAccess lock files (.cdslck/.sLK):")
				for _, f := range rep.ActiveCdsLocks {
					fmt.Printf("  - %s\n", f)
				}
			}
			return nil
		},
	}
}

func cmdLocks(cfg *appConfig, eng *workspace.Engine) *cobra.Command {
	var staleOnly bool
	var olderThan time.Duration
	cmd := &cobra.Command{
		Use:   "locks",
		Short: "List active cellview locks across the lock backend",
		RunE: func(cmd *cobra.Command, _ []string) error {
			wsDir, err := resolveWS(cfg)
			if err != nil {
				return err
			}
			locks, err := eng.Locks(cmd.Context(), wsDir)
			if err != nil {
				return err
			}
			if staleOnly {
				cutoff := time.Now().UTC().Add(-olderThan)
				var filtered []lock.Lock
				for _, l := range locks {
					if l.CreatedAt.Before(cutoff) {
						filtered = append(filtered, l)
					}
				}
				locks = filtered
			}
			if cfg.jsonOut {
				printJSON(jsonEnvelope{OK: true, Data: locks})
				return nil
			}
			if len(locks) == 0 {
				if staleOnly {
					fmt.Printf("No stale locks older than %s.\n", olderThan)
				} else {
					fmt.Println("No active locks.")
				}
				return nil
			}
			for _, l := range locks {
				exp := ""
				if l.ExpiresAt != nil {
					exp = "\texpires=" + l.ExpiresAt.Format(time.RFC3339)
				}
				fmt.Printf("%s\towner=%s\thost=%s\trepo=%s%s\n", l.Target, l.Owner, l.Host, l.Repo, exp)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&staleOnly, "stale", false, "only show locks older than --older-than")
	cmd.Flags().DurationVar(&olderThan, "older-than", 24*time.Hour, "age threshold for --stale")
	return cmd
}

func cmdCache(cfg *appConfig) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "cache",
		Short: "Inspect and garbage-collect the shared snapshot cache",
	}
	var maxAge time.Duration
	var dryRun bool
	var cacheDir string
	gcCmd := &cobra.Command{
		Use:   "gc",
		Short: "Remove cached snapshots older than --max-age",
		RunE: func(_ *cobra.Command, _ []string) error {
			store, err := cache.NewStore(cacheDir, git.NewClient())
			if err != nil {
				return err
			}
			rep, err := store.GC(maxAge, dryRun)
			if err != nil {
				return err
			}
			mode := "removed"
			if dryRun {
				mode = "would remove"
			}
			succeed(cfg, rep, fmt.Sprintf("Cache GC (%s): scanned %d snapshot(s), %s %d (%d bytes)",
				rep.CacheDir, rep.Scanned, mode, rep.Removed, rep.ReclaimedBytes))
			return nil
		},
	}
	gcCmd.Flags().DurationVar(&maxAge, "max-age", 30*24*time.Hour, "remove snapshots older than this duration")
	gcCmd.Flags().BoolVar(&dryRun, "dry-run", false, "report snapshots that would be removed without deleting")
	gcCmd.Flags().StringVar(&cacheDir, "cache-dir", "", "override cache directory (defaults to CASTOR_CACHE_DIR or ~/.castor/cache)")
	cmd.AddCommand(gcCmd)
	return cmd
}

func cmdConfig(cfg *appConfig, eng *workspace.Engine) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "List or switch named chip configurations in castor.yaml",
	}
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List named configuration profiles in castor.yaml",
		RunE: func(_ *cobra.Command, _ []string) error {
			wsDir, err := resolveWS(cfg)
			if err != nil {
				return err
			}
			m, err := manifest.LoadManifest(filepath.Join(wsDir, "castor.yaml"))
			if err != nil {
				return err
			}
			names := m.ConfigNames()
			if cfg.jsonOut {
				printJSON(jsonEnvelope{OK: true, Data: map[string]any{"active": m.ActiveConfig, "configs": m.Configs}})
				return nil
			}
			if len(names) == 0 {
				fmt.Println("No named configurations defined in castor.yaml.")
				return nil
			}
			for _, name := range names {
				mark := " "
				if name == m.ActiveConfig {
					mark = "*"
				}
				fmt.Printf("%s %s\t%s\n", mark, name, m.Configs[name].Description)
			}
			return nil
		},
	}
	switchCmd := &cobra.Command{
		Use:   "switch <config-name>",
		Short: "Apply a named configuration override and update the workspace",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			wsDir, err := resolveWS(cfg)
			if err != nil {
				return err
			}
			manifestPath := filepath.Join(wsDir, "castor.yaml")
			m, err := manifest.LoadManifest(manifestPath)
			if err != nil {
				return err
			}
			applied, err := m.ApplyConfig(args[0])
			if err != nil {
				return err
			}
			if err := manifest.SaveManifest(manifestPath, applied); err != nil {
				return err
			}
			st, err := eng.Update(c.Context(), wsDir)
			if err != nil {
				return err
			}
			succeed(cfg, st, fmt.Sprintf("Switched workspace %s to configuration %q", st.Project, args[0]))
			return nil
		},
	}
	cmd.AddCommand(listCmd, switchCmd)
	return cmd
}

func cmdUI(cfg *appConfig, eng *workspace.Engine) *cobra.Command {
	var addr string
	cmd := &cobra.Command{
		Use:   "ui",
		Short: "Launch the local designer workspace web GUI",
		RunE: func(_ *cobra.Command, _ []string) error {
			wsDir, err := resolveWS(cfg)
			if err != nil {
				return err
			}
			fmt.Printf("Castor local workspace UI listening on http://%s (workspace=%s)\n", addr, wsDir)
			srv := &http.Server{
				Addr:              addr,
				Handler:           eng.NewLocalUIHandler(wsDir, cfg.owner),
				ReadHeaderTimeout: 10 * time.Second,
			}
			return srv.ListenAndServe()
		},
	}
	cmd.Flags().StringVar(&addr, "addr", "127.0.0.1:8421", "local listen address")
	return cmd
}

func cmdHistory(cfg *appConfig, eng *workspace.Engine) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "history <lib>/<cell>/<view>",
		Short: "Show revision history for a cellview",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			wsDir, err := resolveWS(cfg)
			if err != nil {
				return err
			}
			entries, err := eng.History(cmd.Context(), wsDir, args[0], limit)
			if err != nil {
				return err
			}
			if cfg.jsonOut {
				printJSON(jsonEnvelope{OK: true, Data: entries})
				return nil
			}
			if len(entries) == 0 {
				fmt.Println("No commits found.")
				return nil
			}
			for _, e := range entries {
				fmt.Printf("%s  %s  %-14s  %s\n", e.ShortSHA, e.Date, e.Author, e.Message)
			}
			return nil
		},
	}
	cmd.Flags().IntVarP(&limit, "limit", "n", 20, "max commits to show")
	return cmd
}

func cmdDiff(cfg *appConfig, eng *workspace.Engine) *cobra.Command {
	var fromRev, toRev string
	cmd := &cobra.Command{
		Use:   "diff <lib>/<cell>/<view>",
		Short: "Show file changes for a cellview between revisions or working tree",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			wsDir, err := resolveWS(cfg)
			if err != nil {
				return err
			}
			out, err := eng.Diff(cmd.Context(), wsDir, args[0], fromRev, toRev)
			if err != nil {
				return err
			}
			if cfg.jsonOut {
				printJSON(jsonEnvelope{OK: true, Data: map[string]string{"target": args[0], "diff": out}})
				return nil
			}
			if strings.TrimSpace(out) == "" {
				fmt.Println("No differences.")
				return nil
			}
			fmt.Print(out)
			return nil
		},
	}
	cmd.Flags().StringVar(&fromRev, "from", "HEAD", "base revision")
	cmd.Flags().StringVar(&toRev, "to", "", "target revision (defaults to working tree)")
	return cmd
}

func cmdCatalog(cfg *appConfig, eng *workspace.Engine) *cobra.Command {
	catCmd := &cobra.Command{
		Use:   "catalog",
		Short: "Manage IP catalog releases and lifecycle states",
	}

	var ipFilter, stateFilter, verFilter string
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List IP releases from the catalog",
		RunE: func(cmd *cobra.Command, _ []string) error {
			wsDir, _ := resolveWS(cfg)
			client, err := eng.CatalogClientForWorkspace(wsDir)
			if err != nil {
				return err
			}
			releases, err := client.ListReleases(cmd.Context(), ipFilter, stateFilter, verFilter)
			if err != nil {
				return err
			}
			if cfg.jsonOut {
				printJSON(jsonEnvelope{OK: true, Data: releases})
				return nil
			}
			if len(releases) == 0 {
				fmt.Println("No catalog releases found.")
				return nil
			}
			for _, r := range releases {
				sha := r.CommitSHA
				if len(sha) > 10 {
					sha = sha[:10]
				}
				fmt.Printf("%-16s %-12s %-14s %s  %s\n", r.IPName, r.Version, r.State, sha, r.Notes)
			}
			return nil
		},
	}
	listCmd.Flags().StringVar(&ipFilter, "ip", "", "filter by IP name")
	listCmd.Flags().StringVar(&stateFilter, "state", "", "filter by FSM state")
	listCmd.Flags().StringVar(&verFilter, "version", "", "filter by version")

	var pubIP, pubVer, pubRepo, pubCommit, pubState, pubTree, pubNotes string
	publishCmd := &cobra.Command{
		Use:   "publish",
		Short: "Publish a new IP release into the catalog (requires lead/admin token)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			wsDir, _ := resolveWS(cfg)
			client, err := eng.CatalogClientForWorkspace(wsDir)
			if err != nil {
				return err
			}
			st := catalog.State(pubState)
			rel, err := client.PublishRelease(cmd.Context(), catalog.PublishRequest{
				IPName:     pubIP,
				Version:    pubVer,
				Repo:       pubRepo,
				CommitSHA:  pubCommit,
				State:      st,
				TreeSHA256: pubTree,
				Notes:      pubNotes,
				Actor:      workspace.CurrentOwner(cfg.owner),
			})
			if err != nil {
				return err
			}
			succeed(cfg, rel, fmt.Sprintf("Published %s@%s (%s)", rel.IPName, rel.Version, rel.State))
			return nil
		},
	}
	publishCmd.Flags().StringVar(&pubIP, "ip", "", "IP name")
	publishCmd.Flags().StringVar(&pubVer, "version", "", "IP version/tag")
	publishCmd.Flags().StringVar(&pubRepo, "repo", "", "repository URL")
	publishCmd.Flags().StringVar(&pubCommit, "commit", "", "commit SHA")
	publishCmd.Flags().StringVar(&pubState, "state", "DRAFT", "initial state")
	publishCmd.Flags().StringVar(&pubTree, "tree-sha256", "", "optional tree SHA-256")
	publishCmd.Flags().StringVar(&pubNotes, "notes", "", "release notes")
	_ = publishCmd.MarkFlagRequired("ip")
	_ = publishCmd.MarkFlagRequired("version")
	_ = publishCmd.MarkFlagRequired("repo")
	_ = publishCmd.MarkFlagRequired("commit")

	var promIP, promVer, promState, promNotes string
	promoteCmd := &cobra.Command{
		Use:   "promote",
		Short: "Promote an IP release to a higher lifecycle gate (requires lead/admin token)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			wsDir, _ := resolveWS(cfg)
			client, err := eng.CatalogClientForWorkspace(wsDir)
			if err != nil {
				return err
			}
			toState, err := catalog.ParseState(promState)
			if err != nil {
				return err
			}
			rel, err := client.PromoteRelease(cmd.Context(), catalog.PromoteRequest{
				IPName:  promIP,
				Version: promVer,
				ToState: toState,
				Notes:   promNotes,
				Actor:   workspace.CurrentOwner(cfg.owner),
			})
			if err != nil {
				return err
			}
			succeed(cfg, rel, fmt.Sprintf("Promoted %s@%s -> %s", rel.IPName, rel.Version, rel.State))
			return nil
		},
	}
	promoteCmd.Flags().StringVar(&promIP, "ip", "", "IP name")
	promoteCmd.Flags().StringVar(&promVer, "version", "", "IP version/tag")
	promoteCmd.Flags().StringVar(&promState, "to", "", "target state (REVIEW, DRC_CLEAN, LVS_CLEAN, VERIFIED, TAPEOUT_READY, FROZEN)")
	promoteCmd.Flags().StringVar(&promNotes, "notes", "", "promotion notes")
	_ = promoteCmd.MarkFlagRequired("ip")
	_ = promoteCmd.MarkFlagRequired("version")
	_ = promoteCmd.MarkFlagRequired("to")

	catCmd.AddCommand(listCmd, publishCmd, promoteCmd)
	return catCmd
}

func cmdWhereUsed(cfg *appConfig, eng *workspace.Engine) *cobra.Command {
	var ver string
	cmd := &cobra.Command{
		Use:   "where-used <ip-name>",
		Short: "Query which chip projects consume an IP block",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			wsDir, _ := resolveWS(cfg)
			client, err := eng.CatalogClientForWorkspace(wsDir)
			if err != nil {
				return err
			}
			deps, err := client.WhereUsed(cmd.Context(), args[0], ver)
			if err != nil {
				return err
			}
			if cfg.jsonOut {
				printJSON(jsonEnvelope{OK: true, Data: deps})
				return nil
			}
			if len(deps) == 0 {
				fmt.Println("No consuming projects found.")
				return nil
			}
			for _, d := range deps {
				sha := d.CommitSHA
				if len(sha) > 10 {
					sha = sha[:10]
				}
				fmt.Printf("%s@%s -> project=%s (%s) commit=%s\n", d.IPName, d.IPVersion, d.Project, d.ProjectVersion, sha)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&ver, "version", "", "filter by IP version")
	return cmd
}

func cmdRelease(cfg *appConfig, eng *workspace.Engine) *cobra.Command {
	relCmd := &cobra.Command{
		Use:   "release",
		Short: "Freeze and verify immutable tapeout snapshots",
	}

	var outPath string
	freezeCmd := &cobra.Command{
		Use:   "freeze <name>",
		Short: "Seal workspace state and SHA-256 file hashes for tapeout",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			wsDir, err := resolveWS(cfg)
			if err != nil {
				return err
			}
			seal, writtenPath, err := eng.Freeze(cmd.Context(), wsDir, args[0], cfg.owner, outPath)
			if err != nil {
				return err
			}
			succeed(cfg, map[string]any{"path": writtenPath, "seal": seal}, fmt.Sprintf("Froze %s -> %s (bundle=%s)", seal.Name, writtenPath, seal.BundleSHA256[:12]))
			return nil
		},
	}
	freezeCmd.Flags().StringVarP(&outPath, "out", "o", "", "output freeze seal file path")

	verifyCmd := &cobra.Command{
		Use:   "verify <seal-file>",
		Short: "Verify workspace files match a frozen tapeout seal",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			wsDir, err := resolveWS(cfg)
			if err != nil {
				return err
			}
			rep, err := eng.VerifyFreeze(wsDir, args[0])
			if err != nil {
				return err
			}
			if cfg.jsonOut {
				printJSON(jsonEnvelope{OK: rep.OK, Data: rep})
			} else if rep.OK {
				fmt.Printf("Seal %s verified OK.\n", rep.SealName)
			} else {
				fmt.Printf("Seal %s verification FAILED:\n", rep.SealName)
				for _, m := range rep.Mismatches {
					fmt.Printf("  - %s\n", m)
				}
			}
			if !rep.OK {
				return fmt.Errorf("freeze verification failed with %d mismatch(es)", len(rep.Mismatches))
			}
			return nil
		},
	}

	relCmd.AddCommand(freezeCmd, verifyCmd)
	return relCmd
}

func cmdBOM(cfg *appConfig, eng *workspace.Engine) *cobra.Command {
	var format string
	cmd := &cobra.Command{
		Use:   "bom",
		Short: "Export resolved tapeout Bill of Materials from castor.lock",
		RunE: func(_ *cobra.Command, _ []string) error {
			wsDir, err := resolveWS(cfg)
			if err != nil {
				return err
			}
			if cfg.jsonOut && format == "" {
				format = "json"
			}
			out, err := eng.BOM(wsDir, format)
			if err != nil {
				return err
			}
			if cfg.jsonOut {
				var parsed any
				if err := json.Unmarshal([]byte(out), &parsed); err == nil {
					printJSON(jsonEnvelope{OK: true, Data: parsed})
					return nil
				}
			}
			fmt.Print(out)
			return nil
		},
	}
	cmd.Flags().StringVar(&format, "format", "md", "output format (md or json)")
	return cmd
}

func cmdDoctor(cfg *appConfig, eng *workspace.Engine) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check git, git-lfs, cache permissions, and lock backend connectivity",
		RunE: func(_ *cobra.Command, _ []string) error {
			wsDir, _ := resolveWS(cfg)
			rep := eng.Doctor(context.Background(), wsDir)
			if cfg.jsonOut {
				printJSON(jsonEnvelope{OK: rep.OK, Data: rep})
				return nil
			}
			fmt.Printf("git:       %v (%s)\n", rep.Tools.GitInstalled, rep.Tools.GitVersion)
			fmt.Printf("git-lfs:   %v (%s)\n", rep.Tools.LFSInstalled, rep.Tools.LFSVersion)
			fmt.Printf("cache:     %s (writable=%v)\n", rep.CacheDir, rep.CacheWritable)
			if rep.WorkspaceDir != "" {
				fmt.Printf("workspace: %s\n", rep.WorkspaceDir)
				fmt.Printf("backend:   %s (reachable=%v)\n", rep.LockBackend, rep.LockReachable)
				if rep.LockError != "" {
					fmt.Printf("lock err:  %s\n", rep.LockError)
				}
				fmt.Printf("cdslck:    %d active lock file(s)\n", len(rep.ActiveCdsLocks))
			}
			if !rep.OK {
				return fmt.Errorf("doctor checks failed")
			}
			return nil
		},
	}
}

func cmdVersion(cfg *appConfig) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print Castor version",
		Run: func(_ *cobra.Command, _ []string) {
			succeed(cfg, map[string]string{"version": version}, "castor "+version)
		},
	}
}
