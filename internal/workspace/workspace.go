package workspace

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/castor-eda/castor/internal/cache"
	"github.com/castor-eda/castor/internal/catalog"
	"github.com/castor-eda/castor/internal/cellview"
	"github.com/castor-eda/castor/internal/freeze"
	"github.com/castor-eda/castor/internal/git"
	"github.com/castor-eda/castor/internal/lock"
	"github.com/castor-eda/castor/internal/manifest"
)

type CreateOptions struct {
	ManifestPath string
	DestDir      string
	CacheDir     string
}

type CheckoutOptions struct {
	AllViews bool
	Owner    string
	TTL      time.Duration
}

type CheckinOptions struct {
	Message string
	Force   bool
	Owner   string
}

type DoctorReport struct {
	WorkspaceDir   string         `json:"workspace_dir,omitempty"`
	Tools          git.ToolStatus `json:"tools"`
	CacheDir       string         `json:"cache_dir,omitempty"`
	CacheWritable  bool           `json:"cache_writable"`
	LockBackend    string         `json:"lock_backend,omitempty"`
	LockReachable  bool           `json:"lock_reachable"`
	LockError      string         `json:"lock_error,omitempty"`
	ActiveCdsLocks []string       `json:"active_cdslck_files,omitempty"`
	OK             bool           `json:"ok"`
}

type StatusReport struct {
	Project        string           `json:"project"`
	Workspace      string           `json:"workspace"`
	IPs            []IPState        `json:"ips"`
	Checkouts      []CheckoutRecord `json:"checkouts"`
	ActiveCdsLocks []string         `json:"active_cdslck_files,omitempty"`
}

type Engine struct {
	git *git.Client
}

func NewEngine() *Engine {
	return &Engine{git: git.NewClient()}
}

func CurrentOwner(override string) string {
	if strings.TrimSpace(override) != "" {
		return strings.TrimSpace(override)
	}
	if env := strings.TrimSpace(os.Getenv("CASTOR_USER")); env != "" {
		return env
	}
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return "unknown"
}

func currentHost() string {
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "localhost"
	}
	return h
}

func resolveCatalogClient(cfg manifest.LockBackendConfig) *catalog.Client {
	if cfg.Type != manifest.BackendServer || cfg.URL == "" {
		return nil
	}
	token := cfg.Token
	if token == "" {
		token = os.Getenv("CASTOR_TOKEN")
	}
	leadToken := cfg.LeadToken
	if leadToken == "" {
		leadToken = os.Getenv("CASTOR_LEAD_TOKEN")
	}
	adminToken := cfg.AdminToken
	if adminToken == "" {
		adminToken = os.Getenv("CASTOR_ADMIN_TOKEN")
	}
	return catalog.NewClient(cfg.URL, token, leadToken, adminToken)
}

func checkReleaseGates(ctx context.Context, catClient *catalog.Client, ips []manifest.ResolvedIP) error {
	for _, ip := range ips {
		if strings.TrimSpace(ip.MinState) == "" {
			continue
		}
		reqState, err := catalog.ParseState(ip.MinState)
		if err != nil {
			return fmt.Errorf("ip %q has invalid min_state %q: %w", ip.Name, ip.MinState, err)
		}
		if catClient == nil {
			return fmt.Errorf("ip %q requires release gate %s, which needs lock_backend.type=server", ip.Name, reqState)
		}
		rel, err := catClient.GetRelease(ctx, ip.Name, ip.Ref)
		if err != nil {
			return fmt.Errorf("check release gate for %s@%s: %w", ip.Name, ip.Ref, err)
		}
		if rel == nil {
			return fmt.Errorf("release gate failed: %s@%s is not published in IP catalog (requires %s)", ip.Name, ip.Ref, reqState)
		}
		if !catalog.MeetsMinState(rel.State, reqState) {
			return fmt.Errorf("release gate failed: %s@%s is in state %s (requires at least %s)", ip.Name, ip.Ref, rel.State, reqState)
		}
	}
	return nil
}

func syncWhereUsedBestEffort(ctx context.Context, catClient *catalog.Client, project string, ips []manifest.ResolvedIP, owner string) {
	if catClient == nil {
		return
	}
	deps := make([]catalog.ProjectDep, 0, len(ips))
	for _, ip := range ips {
		deps = append(deps, catalog.ProjectDep{
			Project:        project,
			ProjectVersion: "workspace",
			IPName:         ip.Name,
			IPVersion:      ip.Ref,
			CommitSHA:      ip.Commit,
		})
	}
	_ = catClient.RegisterProjectDeps(ctx, catalog.RegisterDepsRequest{
		Project:        project,
		ProjectVersion: "workspace",
		Actor:          owner,
		Host:           currentHost(),
		Deps:           deps,
	})
}

func (e *Engine) InitRepo(dir string, project string, backend string) error {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if project == "" {
		project = filepath.Base(absDir)
	}
	if backend == "" {
		backend = manifest.BackendLFS
	}
	m := &manifest.Manifest{
		Version:     1,
		Project:     project,
		LockBackend: manifest.LockBackendConfig{Type: backend},
		Cache:       manifest.CacheConfig{Dir: "~/.castor/cache"},
		IPs:         []manifest.IPSpec{},
	}
	manifestPath := filepath.Join(absDir, "castor.yaml")
	if _, err := os.Stat(manifestPath); err == nil {
		return fmt.Errorf("castor.yaml already exists in %s", absDir)
	}
	if err := manifest.SaveManifest(manifestPath, m); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(absDir, ".gitignore"), []byte(cellview.DefaultGitIgnore()), 0644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(absDir, ".gitattributes"), []byte(cellview.DefaultGitAttributes()), 0644); err != nil {
		return err
	}
	return nil
}

func (e *Engine) Create(ctx context.Context, opts CreateOptions) (*State, error) {
	absManifest, err := filepath.Abs(opts.ManifestPath)
	if err != nil {
		return nil, err
	}
	m, err := manifest.LoadManifest(absManifest)
	if err != nil {
		return nil, err
	}

	destDir := opts.DestDir
	if destDir == "" {
		destDir = filepath.Join(filepath.Dir(absManifest), m.Project+"_ws")
	}
	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(StatePath(absDest)); err == nil {
		return nil, fmt.Errorf("workspace already exists at %s", absDest)
	}

	cachePref := opts.CacheDir
	if cachePref == "" {
		cachePref = m.Cache.Dir
	}
	cacheStore, err := cache.NewStore(cachePref, e.git)
	if err != nil {
		return nil, err
	}

	lf, err := manifest.NewResolver(cacheStore).Resolve(ctx, m)
	if err != nil {
		return nil, err
	}

	catClient := resolveCatalogClient(m.LockBackend)
	if err := checkReleaseGates(ctx, catClient, lf.IPs); err != nil {
		return nil, err
	}

	if err := os.MkdirAll(absDest, 0755); err != nil {
		return nil, err
	}

	ipStates := make(map[string]IPState, len(lf.IPs))
	for _, rip := range lf.IPs {
		commit, snapDir, err := cacheStore.ResolveAndFetch(ctx, rip.Repo, rip.Ref)
		if err != nil {
			return nil, err
		}
		ipSt := IPState{
			Name:        rip.Name,
			Repo:        rip.Repo,
			Ref:         rip.Ref,
			Commit:      commit,
			Mode:        rip.Mode,
			SnapshotDir: snapDir,
			Libraries:   rip.Libraries,
		}
		if rip.Mode == manifest.ModeEditable {
			workDir := filepath.Join(absDest, "ips", rip.Name)
			if err := e.git.CloneWorktree(ctx, rip.Repo, rip.Ref, workDir); err != nil {
				return nil, fmt.Errorf("clone editable ip %s: %w", rip.Name, err)
			}
			_ = setGitConfig(ctx, workDir, "core.fileMode", "false")
			if err := cache.MaterializeReadOnly(snapDir, workDir, nil); err != nil {
				return nil, fmt.Errorf("materialize hardlinks for %s: %w", rip.Name, err)
			}
			_ = refreshGitIndex(ctx, workDir)
			ipSt.WorkDir = workDir
		}
		ipStates[rip.Name] = ipSt
	}

	st := &State{
		Project:     m.Project,
		Manifest:    absManifest,
		CacheDir:    cacheStore.Root(),
		LockBackend: m.LockBackend,
		CDSIncludes: m.CDSIncludes,
		IPs:         ipStates,
		Checkouts:   make(map[string]CheckoutRecord),
	}

	if err := manifest.SaveLockfile(filepath.Join(absDest, "castor.lock"), lf); err != nil {
		return nil, err
	}
	if err := GenerateCDSLib(absDest, st); err != nil {
		return nil, err
	}
	if err := SaveState(absDest, st); err != nil {
		return nil, err
	}
	syncWhereUsedBestEffort(ctx, catClient, m.Project, lf.IPs, CurrentOwner(""))
	return st, nil
}

func (e *Engine) Update(ctx context.Context, wsDir string) (*State, error) {
	st, err := LoadState(wsDir)
	if err != nil {
		return nil, err
	}
	m, err := manifest.LoadManifest(st.Manifest)
	if err != nil {
		return nil, err
	}
	cacheStore, err := cache.NewStore(st.CacheDir, e.git)
	if err != nil {
		return nil, err
	}
	lf, err := manifest.NewResolver(cacheStore).Resolve(ctx, m)
	if err != nil {
		return nil, err
	}

	catClient := resolveCatalogClient(m.LockBackend)
	if err := checkReleaseGates(ctx, catClient, lf.IPs); err != nil {
		return nil, err
	}

	newIPs := make(map[string]IPState, len(lf.IPs))
	newSet := make(map[string]bool, len(lf.IPs))
	for _, rip := range lf.IPs {
		newSet[rip.Name] = true
	}
	for _, co := range st.Checkouts {
		if !newSet[co.IP] {
			return nil, fmt.Errorf("cannot remove ip %q from workspace while %s is checked out", co.IP, co.Target)
		}
	}

	for _, rip := range lf.IPs {
		commit, snapDir, err := cacheStore.ResolveAndFetch(ctx, rip.Repo, rip.Ref)
		if err != nil {
			return nil, err
		}
		prev, existed := st.IPs[rip.Name]
		ipSt := IPState{
			Name:        rip.Name,
			Repo:        rip.Repo,
			Ref:         rip.Ref,
			Commit:      commit,
			Mode:        rip.Mode,
			SnapshotDir: snapDir,
			Libraries:   rip.Libraries,
		}
		if rip.Mode == manifest.ModeEditable {
			workDir := filepath.Join(wsDir, "ips", rip.Name)
			if !existed || prev.WorkDir == "" {
				if err := e.git.CloneWorktree(ctx, rip.Repo, rip.Ref, workDir); err != nil {
					return nil, err
				}
				_ = setGitConfig(ctx, workDir, "core.fileMode", "false")
			} else {
				workDir = prev.WorkDir
				if err := e.git.FetchOrigin(ctx, workDir); err != nil {
					return nil, err
				}
				curHead, err := e.git.HeadSHA(ctx, workDir)
				if err != nil {
					return nil, err
				}
				if curHead != commit {
					if err := e.git.FastForwardPull(ctx, workDir, rip.Ref, commit); err != nil {
						return nil, fmt.Errorf("update ip %s (checkout conflict with upstream?): %w", rip.Name, err)
					}
				}
			}
			var skip []string
			for _, co := range st.Checkouts {
				if co.IP == rip.Name {
					skip = append(skip, co.RepoRelDir)
				}
			}
			if err := cache.MaterializeReadOnly(snapDir, workDir, skip); err != nil {
				return nil, err
			}
			_ = refreshGitIndex(ctx, workDir)
			ipSt.WorkDir = workDir
		}
		newIPs[rip.Name] = ipSt
	}

	st.IPs = newIPs
	st.LockBackend = m.LockBackend
	st.CDSIncludes = m.CDSIncludes
	if err := manifest.SaveLockfile(filepath.Join(wsDir, "castor.lock"), lf); err != nil {
		return nil, err
	}
	if err := GenerateCDSLib(wsDir, st); err != nil {
		return nil, err
	}
	if err := SaveState(wsDir, st); err != nil {
		return nil, err
	}
	syncWhereUsedBestEffort(ctx, catClient, m.Project, lf.IPs, CurrentOwner(""))
	return st, nil
}

func (e *Engine) Checkout(ctx context.Context, wsDir, target string, opts CheckoutOptions) ([]CheckoutRecord, error) {
	st, err := LoadState(wsDir)
	if err != nil {
		return nil, err
	}
	owner := CurrentOwner(opts.Owner)

	targets, err := e.expandTarget(st, target, opts.AllViews)
	if err != nil {
		return nil, err
	}

	var records []CheckoutRecord
	var newlyAcquired []CheckoutRecord
	for _, t := range targets {
		_, alreadyHeld := st.Checkouts[t]
		rec, err := e.checkoutSingle(ctx, wsDir, st, t, owner, opts.TTL)
		if err != nil {
			for i := len(newlyAcquired) - 1; i >= 0; i-- {
				_ = e.Cancel(ctx, wsDir, newlyAcquired[i].Target, owner)
			}
			return nil, err
		}
		records = append(records, *rec)
		if !alreadyHeld {
			newlyAcquired = append(newlyAcquired, *rec)
		}
	}
	return records, nil
}

func (e *Engine) checkoutSingle(ctx context.Context, wsDir string, st *State, target, owner string, ttl time.Duration) (*CheckoutRecord, error) {
	if existing, ok := st.Checkouts[target]; ok {
		return &existing, nil
	}
	ipSt, cv, err := locateCellView(st, target)
	if err != nil {
		return nil, err
	}
	if ipSt.Mode != manifest.ModeEditable {
		return nil, fmt.Errorf("ip %q is readonly; cannot checkout %s", ipSt.Name, target)
	}

	localHead, err := e.git.HeadSHA(ctx, ipSt.WorkDir)
	if err != nil {
		return nil, err
	}
	remoteHead, remoteErr := e.git.RemoteRefSHA(ctx, ipSt.WorkDir, ipSt.Ref)
	if remoteErr != nil {
		if st.LockBackend.Type != manifest.BackendLocal {
			return nil, fmt.Errorf("check remote HEAD for ip %q: %w", ipSt.Name, remoteErr)
		}
	} else if remoteHead != localHead {
		return nil, fmt.Errorf("stale workspace for ip %q (local %s, remote %s); run 'castor ws update' before checking out %s",
			ipSt.Name, shortSHA(localHead), shortSHA(remoteHead), target)
	}

	locker, err := lock.NewLocker(st.LockBackend, wsDir, ipSt.WorkDir, e.git)
	if err != nil {
		return nil, err
	}

	lk, err := locker.Acquire(ctx, lock.AcquireRequest{
		Repo:       ipSt.Repo,
		Target:     cv.Target(),
		Anchor:     cv.Anchor,
		Owner:      owner,
		Host:       currentHost(),
		Workspace:  wsDir,
		TTLSeconds: int64(ttl.Seconds()),
	})
	if err != nil {
		return nil, err
	}

	if err := cache.CopyOnWriteDir(cv.Dir); err != nil {
		_ = locker.Release(ctx, lock.ReleaseRequest{
			Repo:   ipSt.Repo,
			Target: cv.Target(),
			Anchor: cv.Anchor,
			Owner:  owner,
		})
		return nil, fmt.Errorf("copy-on-write %s: %w", cv.Target(), err)
	}

	rec := CheckoutRecord{
		Target:       cv.Target(),
		IP:           ipSt.Name,
		Repo:         ipSt.Repo,
		RepoRelDir:   cv.RepoRelDir,
		Anchor:       cv.Anchor,
		LockID:       lk.ID,
		Owner:        lk.Owner,
		CheckedOutAt: lk.CreatedAt,
	}
	st.Checkouts[cv.Target()] = rec
	if err := SaveState(wsDir, st); err != nil {
		return nil, err
	}
	return &rec, nil
}

func (e *Engine) Checkin(ctx context.Context, wsDir, target string, opts CheckinOptions) error {
	if strings.TrimSpace(opts.Message) == "" {
		return fmt.Errorf("checkin commit message is required (-m)")
	}
	st, err := LoadState(wsDir)
	if err != nil {
		return err
	}
	co, ok := st.Checkouts[target]
	if !ok {
		return fmt.Errorf("%s is not checked out in this workspace", target)
	}
	ipSt := st.IPs[co.IP]
	owner := CurrentOwner(opts.Owner)

	if !opts.Force && co.Owner != owner {
		return fmt.Errorf("%w: checkout held by %s (pass --force to override)", lock.ErrNotLockOwner, co.Owner)
	}

	absCellDir := filepath.Join(ipSt.WorkDir, filepath.FromSlash(co.RepoRelDir))
	if !opts.Force {
		activeLocks, err := cellview.FindActiveCdsLocks(absCellDir)
		if err != nil {
			return err
		}
		if len(activeLocks) > 0 {
			names := make([]string, 0, len(activeLocks))
			for _, al := range activeLocks {
				names = append(names, al.Name)
			}
			return fmt.Errorf("active Virtuoso lock file(s) found in %s (%s); save and close the cellview first or pass --force",
				target, strings.Join(names, ", "))
		}
	}

	libName, cellName, viewName, err := cellview.ParseTarget(target)
	if err != nil {
		return err
	}
	cv, err := cellview.InspectCellViewDir(libName, cellName, viewName, absCellDir, co.RepoRelDir)
	if err != nil {
		return err
	}
	relPaths := make([]string, 0, len(cv.Files))
	for _, f := range cv.Files {
		relPaths = append(relPaths, filepath.ToSlash(filepath.Join(co.RepoRelDir, f)))
	}

	statusOut, err := e.git.StatusDir(ctx, ipSt.WorkDir, co.RepoRelDir)
	if err != nil {
		return err
	}
	didPullRebase := false
	commitUpdated := false
	if strings.TrimSpace(statusOut) != "" {
		if err := e.git.StageCellView(ctx, ipSt.WorkDir, co.RepoRelDir, relPaths); err != nil {
			return err
		}
		if err := e.git.Commit(ctx, ipSt.WorkDir, opts.Message); err != nil {
			return err
		}
		if pushErr := e.git.Push(ctx, ipSt.WorkDir, ipSt.Ref); pushErr != nil {
			if rebaseErr := e.git.PullRebase(ctx, ipSt.WorkDir, ipSt.Ref); rebaseErr != nil {
				return fmt.Errorf("push failed (%v) and rebase failed: %w", pushErr, rebaseErr)
			}
			didPullRebase = true
			if retryErr := e.git.Push(ctx, ipSt.WorkDir, ipSt.Ref); retryErr != nil {
				return fmt.Errorf("push failed after rebase: %w", retryErr)
			}
		}
		if newHead, headErr := e.git.HeadSHA(ctx, ipSt.WorkDir); headErr == nil {
			ipSt.Commit = newHead
			st.IPs[co.IP] = ipSt
			commitUpdated = true
		}
	}

	locker, err := lock.NewLocker(st.LockBackend, wsDir, ipSt.WorkDir, e.git)
	if err != nil {
		return err
	}
	if err := locker.Release(ctx, lock.ReleaseRequest{
		Repo:   ipSt.Repo,
		Target: co.Target,
		Anchor: co.Anchor,
		Owner:  owner,
		Force:  opts.Force,
	}); err != nil {
		return err
	}

	delete(st.Checkouts, target)
	if didPullRebase {
		var skip []string
		for _, rem := range st.Checkouts {
			if rem.IP == co.IP {
				skip = append(skip, rem.RepoRelDir)
			}
		}
		if err := cache.SetDirReadOnlyFilesSkipping(ipSt.WorkDir, skip); err != nil {
			return err
		}
	} else {
		if err := cache.SetDirReadOnlyFiles(absCellDir); err != nil {
			return err
		}
	}
	_ = refreshGitIndex(ctx, ipSt.WorkDir)

	if commitUpdated {
		if err := syncLockfileCommit(wsDir, co.IP, ipSt.Commit); err != nil {
			return err
		}
	}
	return SaveState(wsDir, st)
}

func (e *Engine) Cancel(ctx context.Context, wsDir, target, ownerOverride string) error {
	st, err := LoadState(wsDir)
	if err != nil {
		return err
	}
	co, ok := st.Checkouts[target]
	if !ok {
		return fmt.Errorf("%s is not checked out in this workspace", target)
	}
	ipSt := st.IPs[co.IP]
	owner := CurrentOwner(ownerOverride)

	if err := e.git.RestorePath(ctx, ipSt.WorkDir, co.RepoRelDir); err != nil {
		return err
	}
	absCellDir := filepath.Join(ipSt.WorkDir, filepath.FromSlash(co.RepoRelDir))
	if err := cache.SetDirReadOnlyFiles(absCellDir); err != nil {
		return err
	}
	_ = refreshGitIndex(ctx, ipSt.WorkDir)

	locker, err := lock.NewLocker(st.LockBackend, wsDir, ipSt.WorkDir, e.git)
	if err != nil {
		return err
	}
	if err := locker.Release(ctx, lock.ReleaseRequest{
		Repo:   ipSt.Repo,
		Target: co.Target,
		Anchor: co.Anchor,
		Owner:  owner,
	}); err != nil {
		return err
	}

	delete(st.Checkouts, target)
	return SaveState(wsDir, st)
}

func (e *Engine) History(ctx context.Context, wsDir, target string, limit int) ([]git.CommitEntry, error) {
	st, err := LoadState(wsDir)
	if err != nil {
		return nil, err
	}
	ipSt, cv, err := locateCellView(st, target)
	if err != nil {
		return nil, err
	}
	repoDir := ipSt.WorkDir
	if repoDir == "" {
		return nil, fmt.Errorf("ip %q is readonly without a local git worktree; clone editable or inspect remote", ipSt.Name)
	}
	return e.git.LogPath(ctx, repoDir, cv.RepoRelDir, limit)
}

func (e *Engine) Diff(ctx context.Context, wsDir, target, fromRev, toRev string) (string, error) {
	st, err := LoadState(wsDir)
	if err != nil {
		return "", err
	}
	ipSt, cv, err := locateCellView(st, target)
	if err != nil {
		return "", err
	}
	if ipSt.WorkDir == "" {
		return "", fmt.Errorf("ip %q has no local git worktree", ipSt.Name)
	}
	if fromRev == "" {
		fromRev = "HEAD"
	}
	return e.git.DiffStatPath(ctx, ipSt.WorkDir, cv.RepoRelDir, fromRev, toRev)
}

func (e *Engine) Freeze(ctx context.Context, wsDir, name, ownerOverride, outPath string) (*freeze.Seal, string, error) {
	if strings.TrimSpace(name) == "" {
		return nil, "", fmt.Errorf("freeze name is required")
	}
	st, err := LoadState(wsDir)
	if err != nil {
		return nil, "", err
	}
	if len(st.Checkouts) > 0 {
		return nil, "", fmt.Errorf("cannot freeze workspace with %d active checkout(s); checkin or cancel first", len(st.Checkouts))
	}

	m, err := manifest.LoadManifest(st.Manifest)
	if err != nil {
		return nil, "", err
	}
	lf, err := manifest.LoadLockfile(filepath.Join(wsDir, "castor.lock"))
	if err != nil {
		return nil, "", err
	}
	catClient := resolveCatalogClient(m.LockBackend)
	if err := checkReleaseGates(ctx, catClient, lf.IPs); err != nil {
		return nil, "", err
	}

	var ipNames []string
	for k := range st.IPs {
		ipNames = append(ipNames, k)
	}
	sort.Strings(ipNames)

	ipSeals := make([]freeze.IPSeal, 0, len(ipNames))
	for _, ipName := range ipNames {
		ip := st.IPs[ipName]
		dir := ip.SnapshotDir
		if ip.Mode == manifest.ModeEditable {
			dir = ip.WorkDir
			clean, dirtyOut, cleanErr := e.git.IsWorkingTreeClean(ctx, dir)
			if cleanErr != nil {
				return nil, "", fmt.Errorf("check clean tree for ip %s: %w", ipName, cleanErr)
			}
			if !clean {
				return nil, "", fmt.Errorf("ip %q has uncommitted changes; commit or discard before freezing:\n%s", ipName, dirtyOut)
			}
			if activeLocks, lckErr := cellview.FindActiveCdsLocks(dir); lckErr == nil && len(activeLocks) > 0 {
				return nil, "", fmt.Errorf("ip %q has active Virtuoso lock file %s; close cellviews before freezing", ipName, activeLocks[0].Name)
			}
		}
		count, treeHash, files, err := freeze.HashDir(dir)
		if err != nil {
			return nil, "", fmt.Errorf("hash ip %s: %w", ipName, err)
		}
		ipSeals = append(ipSeals, freeze.IPSeal{
			Name:       ip.Name,
			Repo:       ip.Repo,
			Ref:        ip.Ref,
			Commit:     ip.Commit,
			Mode:       ip.Mode,
			Libraries:  ip.Libraries,
			FileCount:  count,
			TreeSHA256: treeHash,
			Files:      files,
		})
	}

	seal := &freeze.Seal{
		Version:      1,
		Name:         name,
		Project:      st.Project,
		CreatedAt:    time.Now().UTC(),
		CreatedBy:    CurrentOwner(ownerOverride),
		BundleSHA256: freeze.ComputeBundleHash(ipSeals),
		IPs:          ipSeals,
	}
	if outPath == "" {
		outPath = filepath.Join(wsDir, fmt.Sprintf("castor-freeze-%s.json", name))
	}
	if err := freeze.SaveSeal(outPath, seal); err != nil {
		return nil, "", err
	}

	if catClient != nil {
		deps := make([]catalog.ProjectDep, 0, len(ipSeals))
		for _, ip := range ipSeals {
			deps = append(deps, catalog.ProjectDep{
				Project:        st.Project,
				ProjectVersion: name,
				IPName:         ip.Name,
				IPVersion:      ip.Ref,
				CommitSHA:      ip.Commit,
			})
		}
		_ = catClient.RegisterProjectDeps(ctx, catalog.RegisterDepsRequest{
			Project:        st.Project,
			ProjectVersion: name,
			Actor:          seal.CreatedBy,
			Host:           currentHost(),
			Deps:           deps,
		})
	}

	return seal, outPath, nil
}

func (e *Engine) VerifyFreeze(wsDir, sealPath string) (*freeze.VerifyReport, error) {
	st, err := LoadState(wsDir)
	if err != nil {
		return nil, err
	}
	seal, err := freeze.LoadSeal(sealPath)
	if err != nil {
		return nil, err
	}
	ipDirs := make(map[string]string, len(st.IPs))
	for name, ip := range st.IPs {
		dir := ip.SnapshotDir
		if ip.Mode == manifest.ModeEditable {
			dir = ip.WorkDir
		}
		ipDirs[name] = dir
	}
	rep := freeze.VerifySeal(seal, ipDirs)
	return &rep, nil
}

func (e *Engine) CatalogClientForWorkspace(wsDir string) (*catalog.Client, error) {
	if wsDir != "" {
		st, err := LoadState(wsDir)
		if err == nil {
			c := resolveCatalogClient(st.LockBackend)
			if c != nil {
				return c, nil
			}
			return nil, fmt.Errorf("workspace lock_backend.type is %q (catalog requires server)", st.LockBackend.Type)
		}
	}
	serverURL := strings.TrimSpace(os.Getenv("CASTOR_SERVER"))
	if serverURL == "" {
		return nil, fmt.Errorf("not in a server-backed workspace and CASTOR_SERVER is unset")
	}
	return catalog.NewClient(
		serverURL,
		os.Getenv("CASTOR_TOKEN"),
		os.Getenv("CASTOR_LEAD_TOKEN"),
		os.Getenv("CASTOR_ADMIN_TOKEN"),
	), nil
}

func (e *Engine) Status(wsDir string) (*StatusReport, error) {
	st, err := LoadState(wsDir)
	if err != nil {
		return nil, err
	}
	ips := make([]IPState, 0, len(st.IPs))
	for _, ip := range st.IPs {
		ips = append(ips, ip)
	}
	sort.Slice(ips, func(i, j int) bool { return ips[i].Name < ips[j].Name })

	cos := make([]CheckoutRecord, 0, len(st.Checkouts))
	for _, co := range st.Checkouts {
		cos = append(cos, co)
	}
	sort.Slice(cos, func(i, j int) bool { return cos[i].Target < cos[j].Target })

	var cdsLocks []string
	for _, ip := range ips {
		if ip.Mode != manifest.ModeEditable || ip.WorkDir == "" {
			continue
		}
		found, err := cellview.FindActiveCdsLocks(ip.WorkDir)
		if err != nil {
			continue
		}
		for _, f := range found {
			rel, relErr := filepath.Rel(wsDir, f.Path)
			if relErr != nil {
				rel = f.Path
			}
			cdsLocks = append(cdsLocks, filepath.ToSlash(rel))
		}
	}
	sort.Strings(cdsLocks)

	return &StatusReport{
		Project:        st.Project,
		Workspace:      wsDir,
		IPs:            ips,
		Checkouts:      cos,
		ActiveCdsLocks: cdsLocks,
	}, nil
}

func (e *Engine) Locks(ctx context.Context, wsDir string) ([]lock.Lock, error) {
	st, err := LoadState(wsDir)
	if err != nil {
		return nil, err
	}
	if st.LockBackend.Type == manifest.BackendLFS {
		var all []lock.Lock
		for _, ip := range st.IPs {
			if ip.Mode != manifest.ModeEditable {
				continue
			}
			lkr, err := lock.NewLocker(st.LockBackend, wsDir, ip.WorkDir, e.git)
			if err != nil {
				return nil, err
			}
			locks, err := lkr.List(ctx, ip.Repo)
			if err != nil {
				return nil, err
			}
			all = append(all, locks...)
		}
		return all, nil
	}
	lkr, err := lock.NewLocker(st.LockBackend, wsDir, "", e.git)
	if err != nil {
		return nil, err
	}
	return lkr.List(ctx, "")
}

func (e *Engine) BOM(wsDir, format string) (string, error) {
	lf, err := manifest.LoadLockfile(filepath.Join(wsDir, "castor.lock"))
	if err != nil {
		return "", err
	}
	return manifest.FormatBOM(lf, format)
}

func (e *Engine) Doctor(ctx context.Context, wsDir string) DoctorReport {
	report := DoctorReport{
		WorkspaceDir: wsDir,
		Tools:        e.git.CheckTools(ctx),
	}
	report.OK = report.Tools.GitInstalled

	cachePref := ""
	var st *State
	if wsDir != "" {
		if loaded, err := LoadState(wsDir); err == nil {
			st = loaded
			cachePref = loaded.CacheDir
			report.LockBackend = loaded.LockBackend.Type
		}
	}
	if cacheDir, err := cache.ResolveCacheDir(cachePref); err == nil {
		report.CacheDir = cacheDir
		if mkErr := os.MkdirAll(cacheDir, 0755); mkErr == nil {
			probe := filepath.Join(cacheDir, ".doctor-write-test")
			if wErr := os.WriteFile(probe, []byte("ok"), 0644); wErr == nil {
				_ = os.Remove(probe)
				report.CacheWritable = true
			}
		}
	}

	if st != nil {
		if st.LockBackend.Type == manifest.BackendServer {
			hb := lock.NewHTTPBackend(st.LockBackend.URL, st.LockBackend.Token, "")
			if err := hb.Health(ctx); err != nil {
				report.LockError = err.Error()
				report.OK = false
			} else {
				report.LockReachable = true
			}
		} else {
			report.LockReachable = true
		}

		for _, ip := range st.IPs {
			if ip.Mode == manifest.ModeEditable && ip.WorkDir != "" {
				if active, err := cellview.FindActiveCdsLocks(ip.WorkDir); err == nil {
					for _, a := range active {
						report.ActiveCdsLocks = append(report.ActiveCdsLocks, a.Path)
					}
				}
			}
		}
	} else {
		report.LockReachable = true
	}

	return report
}

func (e *Engine) expandTarget(st *State, target string, allViews bool) ([]string, error) {
	clean := strings.Trim(strings.TrimSpace(target), "/")
	parts := strings.Split(clean, "/")
	if !allViews {
		if _, _, _, err := cellview.ParseTarget(clean); err != nil {
			return nil, err
		}
		return []string{clean}, nil
	}
	if len(parts) != 2 && len(parts) != 3 {
		return nil, fmt.Errorf("invalid target %q for --all-views (expected <lib>/<cell>)", target)
	}
	libName, cellName := parts[0], parts[1]
	for _, ip := range st.IPs {
		for _, lib := range ip.Libraries {
			if lib.Name == libName {
				if ip.Mode != manifest.ModeEditable {
					return nil, fmt.Errorf("ip %q is readonly", ip.Name)
				}
				cellDir := filepath.Join(ip.WorkDir, filepath.FromSlash(lib.Path), cellName)
				entries, err := os.ReadDir(cellDir)
				if err != nil {
					return nil, fmt.Errorf("read cell dir %s: %w", cellDir, err)
				}
				var targets []string
				for _, ent := range entries {
					if ent.IsDir() && !strings.HasPrefix(ent.Name(), ".") {
						targets = append(targets, libName+"/"+cellName+"/"+ent.Name())
					}
				}
				sort.Strings(targets)
				if len(targets) == 0 {
					return nil, fmt.Errorf("no views found under %s/%s", libName, cellName)
				}
				return targets, nil
			}
		}
	}
	return nil, fmt.Errorf("library %q not found in workspace", libName)
}

func locateCellView(st *State, target string) (IPState, *cellview.CellView, error) {
	libName, cellName, viewName, err := cellview.ParseTarget(target)
	if err != nil {
		return IPState{}, nil, err
	}
	for _, ip := range st.IPs {
		for _, lib := range ip.Libraries {
			if lib.Name == libName {
				base := ip.SnapshotDir
				if ip.Mode == manifest.ModeEditable {
					base = ip.WorkDir
				}
				repoRelDir := filepath.ToSlash(filepath.Join(filepath.FromSlash(lib.Path), cellName, viewName))
				absDir := filepath.Join(base, filepath.FromSlash(repoRelDir))
				cv, err := cellview.InspectCellViewDir(libName, cellName, viewName, absDir, repoRelDir)
				if err != nil {
					return IPState{}, nil, err
				}
				return ip, cv, nil
			}
		}
	}
	return IPState{}, nil, fmt.Errorf("library %q not mapped in workspace", libName)
}

func shortSHA(sha string) string {
	if len(sha) > 10 {
		return sha[:10]
	}
	return sha
}

func setGitConfig(ctx context.Context, dir, key, val string) error {
	cmd := exec.CommandContext(ctx, "git", "config", key, val)
	cmd.Dir = dir
	return cmd.Run()
}

func refreshGitIndex(ctx context.Context, dir string) error {
	cmd := exec.CommandContext(ctx, "git", "update-index", "-q", "--refresh")
	cmd.Dir = dir
	return cmd.Run()
}

func syncLockfileCommit(wsDir, ipName, commit string) error {
	lockPath := filepath.Join(wsDir, "castor.lock")
	lf, err := manifest.LoadLockfile(lockPath)
	if err != nil {
		return err
	}
	for i := range lf.IPs {
		if lf.IPs[i].Name == ipName {
			lf.IPs[i].Commit = commit
		}
	}
	lf.GeneratedAt = time.Now().UTC()
	return manifest.SaveLockfile(lockPath, lf)
}
