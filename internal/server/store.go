package server

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/castor-eda/castor/internal/catalog"
	"github.com/castor-eda/castor/internal/lock"
	_ "modernc.org/sqlite"
)

var ErrReleaseExists = errors.New("release already exists")
var ErrReleaseNotFound = errors.New("release not found")

type AuditEntry struct {
	ID        int64     `json:"id"`
	Action    string    `json:"action"`
	Repo      string    `json:"repo"`
	Target    string    `json:"target"`
	Actor     string    `json:"actor"`
	Host      string    `json:"host"`
	Details   string    `json:"details,omitempty"`
	Timestamp time.Time `json:"timestamp"`
}

type Store struct {
	db         *sql.DB
	defaultTTL time.Duration
}

type StoreStats struct {
	ActiveLocks     int
	StaleLocks      int
	TrackedProjects int
	ReleasesByState map[string]int
}

func (s *Store) SetDefaultLockTTL(d time.Duration) {
	s.defaultTTL = d
}

func OpenStore(dbPath string) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)", dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)

	schema := `
CREATE TABLE IF NOT EXISTS locks (
	id TEXT PRIMARY KEY,
	repo TEXT NOT NULL,
	target TEXT NOT NULL,
	anchor TEXT NOT NULL DEFAULT '',
	owner TEXT NOT NULL,
	host TEXT NOT NULL,
	workspace TEXT NOT NULL,
	created_at TEXT NOT NULL,
	UNIQUE(repo, target)
);
CREATE TABLE IF NOT EXISTS audit_log (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	action TEXT NOT NULL,
	repo TEXT NOT NULL,
	target TEXT NOT NULL,
	actor TEXT NOT NULL,
	host TEXT NOT NULL,
	details TEXT NOT NULL DEFAULT '',
	timestamp TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS ip_releases (
	id TEXT PRIMARY KEY,
	ip_name TEXT NOT NULL,
	version TEXT NOT NULL,
	repo TEXT NOT NULL,
	commit_sha TEXT NOT NULL,
	state TEXT NOT NULL,
	tree_sha256 TEXT NOT NULL DEFAULT '',
	notes TEXT NOT NULL DEFAULT '',
	created_by TEXT NOT NULL,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	UNIQUE(ip_name, version)
);
CREATE TABLE IF NOT EXISTS project_deps (
	project TEXT NOT NULL,
	project_version TEXT NOT NULL,
	ip_name TEXT NOT NULL,
	ip_version TEXT NOT NULL,
	commit_sha TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	PRIMARY KEY(project, project_version, ip_name)
);`
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, err
	}
	_, _ = db.Exec(`ALTER TABLE locks ADD COLUMN expires_at TEXT NOT NULL DEFAULT ''`)
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) Acquire(ctx context.Context, req lock.AcquireRequest) (lock.Lock, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return lock.Lock{}, err
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UTC()

	existing, err := scanLockRow(tx.QueryRowContext(
		ctx,
		`SELECT id, repo, target, anchor, owner, host, workspace, created_at, expires_at FROM locks WHERE repo = ? AND target = ?`,
		req.Repo, req.Target,
	))
	if err == nil {
		if existing.ExpiresAt != nil && !existing.ExpiresAt.After(now) {
			if _, delErr := tx.ExecContext(ctx, `DELETE FROM locks WHERE id = ?`, existing.ID); delErr != nil {
				return lock.Lock{}, delErr
			}
			if _, audErr := tx.ExecContext(
				ctx,
				`INSERT INTO audit_log (action, repo, target, actor, host, details, timestamp) VALUES (?, ?, ?, ?, ?, ?, ?)`,
				"EXPIRE_UNLOCK", existing.Repo, existing.Target, "castord", existing.Host, "previous_owner="+existing.Owner, now.Format(time.RFC3339Nano),
			); audErr != nil {
				return lock.Lock{}, audErr
			}
		} else {
			return lock.Lock{}, &lock.LockConflictError{Existing: existing}
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return lock.Lock{}, err
	}

	var expiresAt *time.Time
	var expiresStr string
	ttl := time.Duration(req.TTLSeconds) * time.Second
	if ttl <= 0 && s.defaultTTL > 0 {
		ttl = s.defaultTTL
	}
	if ttl > 0 {
		t := now.Add(ttl)
		expiresAt = &t
		expiresStr = t.Format(time.RFC3339Nano)
	}

	lk := lock.Lock{
		ID:        newID(),
		Repo:      req.Repo,
		Target:    req.Target,
		Anchor:    req.Anchor,
		Owner:     req.Owner,
		Host:      req.Host,
		Workspace: req.Workspace,
		CreatedAt: now,
		ExpiresAt: expiresAt,
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO locks (id, repo, target, anchor, owner, host, workspace, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		lk.ID, lk.Repo, lk.Target, lk.Anchor, lk.Owner, lk.Host, lk.Workspace, now.Format(time.RFC3339Nano), expiresStr,
	); err != nil {
		return lock.Lock{}, err
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO audit_log (action, repo, target, actor, host, details, timestamp) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		"LOCK", lk.Repo, lk.Target, lk.Owner, lk.Host, lk.Workspace, now.Format(time.RFC3339Nano),
	); err != nil {
		return lock.Lock{}, err
	}

	if err := tx.Commit(); err != nil {
		return lock.Lock{}, err
	}
	return lk, nil
}

func (s *Store) Release(ctx context.Context, req lock.ReleaseRequest) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	existing, err := scanLockRow(tx.QueryRowContext(
		ctx,
		`SELECT id, repo, target, anchor, owner, host, workspace, created_at, expires_at FROM locks WHERE repo = ? AND target = ?`,
		req.Repo, req.Target,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return lock.ErrLockNotFound
	}
	if err != nil {
		return err
	}

	if !req.Force && existing.Owner != req.Owner {
		return fmt.Errorf("%w: held by %s", lock.ErrNotLockOwner, existing.Owner)
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM locks WHERE id = ?`, existing.ID); err != nil {
		return err
	}

	action := "UNLOCK"
	details := ""
	if req.Force && existing.Owner != req.Owner {
		action = "FORCE_UNLOCK"
		details = "previous_owner=" + existing.Owner
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO audit_log (action, repo, target, actor, host, details, timestamp) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		action, existing.Repo, existing.Target, req.Owner, existing.Host, details, now,
	); err != nil {
		return err
	}

	return tx.Commit()
}

func (s *Store) Renew(ctx context.Context, req lock.RenewRequest) (lock.Lock, error) {
	if req.TTLSeconds <= 0 {
		return lock.Lock{}, errors.New("ttl_seconds must be positive")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return lock.Lock{}, err
	}
	defer func() { _ = tx.Rollback() }()

	existing, err := scanLockRow(tx.QueryRowContext(
		ctx,
		`SELECT id, repo, target, anchor, owner, host, workspace, created_at, expires_at FROM locks WHERE repo = ? AND target = ?`,
		req.Repo, req.Target,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return lock.Lock{}, lock.ErrLockNotFound
	}
	if err != nil {
		return lock.Lock{}, err
	}
	if existing.Owner != req.Owner {
		return lock.Lock{}, fmt.Errorf("%w: held by %s", lock.ErrNotLockOwner, existing.Owner)
	}

	now := time.Now().UTC()
	exp := now.Add(time.Duration(req.TTLSeconds) * time.Second)
	if _, err := tx.ExecContext(ctx, `UPDATE locks SET expires_at = ? WHERE id = ?`, exp.Format(time.RFC3339Nano), existing.ID); err != nil {
		return lock.Lock{}, err
	}
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO audit_log (action, repo, target, actor, host, details, timestamp) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		"RENEW", existing.Repo, existing.Target, req.Owner, existing.Host, fmt.Sprintf("ttl=%ds", req.TTLSeconds), now.Format(time.RFC3339Nano),
	); err != nil {
		return lock.Lock{}, err
	}
	if err := tx.Commit(); err != nil {
		return lock.Lock{}, err
	}
	existing.ExpiresAt = &exp
	return existing, nil
}

func (s *Store) PurgeExpired(ctx context.Context) (int64, error) {
	now := time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, `SELECT id, repo, target, anchor, owner, host, workspace, created_at, expires_at FROM locks WHERE expires_at != ''`)
	if err != nil {
		return 0, err
	}
	var expired []lock.Lock
	for rows.Next() {
		lk, err := scanLockRow(rows)
		if err != nil {
			rows.Close()
			return 0, err
		}
		if lk.ExpiresAt != nil && !lk.ExpiresAt.After(now) {
			expired = append(expired, lk)
		}
	}
	rows.Close()

	for _, lk := range expired {
		if _, err := tx.ExecContext(ctx, `DELETE FROM locks WHERE id = ?`, lk.ID); err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO audit_log (action, repo, target, actor, host, details, timestamp) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			"EXPIRE_UNLOCK", lk.Repo, lk.Target, "castord", lk.Host, "previous_owner="+lk.Owner, now.Format(time.RFC3339Nano),
		); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return int64(len(expired)), nil
}

func (s *Store) Stats(ctx context.Context) (StoreStats, error) {
	st := StoreStats{ReleasesByState: make(map[string]int)}
	locks, err := s.List(ctx, "")
	if err != nil {
		return st, err
	}
	now := time.Now().UTC()
	st.ActiveLocks = len(locks)
	for _, lk := range locks {
		if now.Sub(lk.CreatedAt) > 24*time.Hour {
			st.StaleLocks++
		}
	}

	rows, err := s.db.QueryContext(ctx, `SELECT state, COUNT(*) FROM ip_releases GROUP BY state`)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var state string
		var cnt int
		if err := rows.Scan(&state, &cnt); err != nil {
			return st, err
		}
		st.ReleasesByState[state] = cnt
	}
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT project) FROM project_deps`).Scan(&st.TrackedProjects)
	return st, rows.Err()
}

func (s *Store) List(ctx context.Context, repo string) ([]lock.Lock, error) {
	_, _ = s.PurgeExpired(ctx)
	query := `SELECT id, repo, target, anchor, owner, host, workspace, created_at, expires_at FROM locks`
	var args []any
	if repo != "" {
		query += ` WHERE repo = ?`
		args = append(args, repo)
	}
	query += ` ORDER BY created_at DESC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []lock.Lock
	for rows.Next() {
		lk, err := scanLockRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, lk)
	}
	return out, rows.Err()
}

func (s *Store) PublishRelease(ctx context.Context, req catalog.PublishRequest) (catalog.Release, error) {
	st := req.State
	if st == "" {
		st = catalog.StateDraft
	} else {
		parsed, err := catalog.ParseState(string(st))
		if err != nil {
			return catalog.Release{}, err
		}
		st = parsed
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return catalog.Release{}, err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = scanReleaseRow(tx.QueryRowContext(
		ctx,
		`SELECT id, ip_name, version, repo, commit_sha, state, tree_sha256, notes, created_by, created_at, updated_at FROM ip_releases WHERE ip_name = ? AND version = ?`,
		req.IPName, req.Version,
	))
	if err == nil {
		return catalog.Release{}, fmt.Errorf("%w: %s@%s", ErrReleaseExists, req.IPName, req.Version)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return catalog.Release{}, err
	}

	now := time.Now().UTC()
	rel := catalog.Release{
		ID:         newID(),
		IPName:     req.IPName,
		Version:    req.Version,
		Repo:       req.Repo,
		CommitSHA:  req.CommitSHA,
		State:      st,
		TreeSHA256: req.TreeSHA256,
		Notes:      req.Notes,
		CreatedBy:  req.Actor,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	ts := now.Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO ip_releases (id, ip_name, version, repo, commit_sha, state, tree_sha256, notes, created_by, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rel.ID, rel.IPName, rel.Version, rel.Repo, rel.CommitSHA, string(rel.State), rel.TreeSHA256, rel.Notes, rel.CreatedBy, ts, ts,
	); err != nil {
		return catalog.Release{}, err
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO audit_log (action, repo, target, actor, host, details, timestamp) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		"PUBLISH", rel.Repo, rel.IPName+"@"+rel.Version, req.Actor, req.Host, "state="+string(rel.State), ts,
	); err != nil {
		return catalog.Release{}, err
	}

	if err := tx.Commit(); err != nil {
		return catalog.Release{}, err
	}
	return rel, nil
}

func (s *Store) PromoteRelease(ctx context.Context, req catalog.PromoteRequest) (catalog.Release, error) {
	toState, err := catalog.ParseState(string(req.ToState))
	if err != nil {
		return catalog.Release{}, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return catalog.Release{}, err
	}
	defer func() { _ = tx.Rollback() }()

	rel, err := scanReleaseRow(tx.QueryRowContext(
		ctx,
		`SELECT id, ip_name, version, repo, commit_sha, state, tree_sha256, notes, created_by, created_at, updated_at FROM ip_releases WHERE ip_name = ? AND version = ?`,
		req.IPName, req.Version,
	))
	if errors.Is(err, sql.ErrNoRows) {
		return catalog.Release{}, fmt.Errorf("%w: %s@%s", ErrReleaseNotFound, req.IPName, req.Version)
	}
	if err != nil {
		return catalog.Release{}, err
	}

	if err := catalog.CanTransition(rel.State, toState); err != nil {
		return catalog.Release{}, err
	}

	prevState := rel.State
	now := time.Now().UTC()
	ts := now.Format(time.RFC3339Nano)
	notes := rel.Notes
	if req.Notes != "" {
		notes = req.Notes
	}

	if _, err := tx.ExecContext(
		ctx,
		`UPDATE ip_releases SET state = ?, notes = ?, updated_at = ? WHERE id = ?`,
		string(toState), notes, ts, rel.ID,
	); err != nil {
		return catalog.Release{}, err
	}

	if _, err := tx.ExecContext(
		ctx,
		`INSERT INTO audit_log (action, repo, target, actor, host, details, timestamp) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		"PROMOTE", rel.Repo, rel.IPName+"@"+rel.Version, req.Actor, req.Host, fmt.Sprintf("%s->%s", prevState, toState), ts,
	); err != nil {
		return catalog.Release{}, err
	}

	if err := tx.Commit(); err != nil {
		return catalog.Release{}, err
	}
	rel.State = toState
	rel.Notes = notes
	rel.UpdatedAt = now
	return rel, nil
}

func (s *Store) ListReleases(ctx context.Context, ipName, stateFilter, version string) ([]catalog.Release, error) {
	query := `SELECT id, ip_name, version, repo, commit_sha, state, tree_sha256, notes, created_by, created_at, updated_at FROM ip_releases WHERE 1=1`
	var args []any
	if ipName != "" {
		query += ` AND ip_name = ?`
		args = append(args, ipName)
	}
	if stateFilter != "" {
		query += ` AND state = ?`
		args = append(args, stateFilter)
	}
	if version != "" {
		query += ` AND version = ?`
		args = append(args, version)
	}
	query += ` ORDER BY updated_at DESC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []catalog.Release
	for rows.Next() {
		rel, err := scanReleaseRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rel)
	}
	return out, rows.Err()
}

func (s *Store) RegisterProjectDeps(ctx context.Context, req catalog.RegisterDepsRequest) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(
		ctx,
		`DELETE FROM project_deps WHERE project = ? AND project_version = ?`,
		req.Project, req.ProjectVersion,
	); err != nil {
		return err
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, dep := range req.Deps {
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO project_deps (project, project_version, ip_name, ip_version, commit_sha, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
			req.Project, req.ProjectVersion, dep.IPName, dep.IPVersion, dep.CommitSHA, now,
		); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func (s *Store) WhereUsed(ctx context.Context, ipName, version string) ([]catalog.ProjectDep, error) {
	query := `SELECT project, project_version, ip_name, ip_version, commit_sha, updated_at FROM project_deps WHERE 1=1`
	var args []any
	if ipName != "" {
		query += ` AND ip_name = ?`
		args = append(args, ipName)
	}
	if version != "" {
		query += ` AND ip_version = ?`
		args = append(args, version)
	}
	query += ` ORDER BY project ASC, project_version ASC, ip_name ASC`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []catalog.ProjectDep
	for rows.Next() {
		var d catalog.ProjectDep
		var ts string
		if err := rows.Scan(&d.Project, &d.ProjectVersion, &d.IPName, &d.IPVersion, &d.CommitSHA, &ts); err != nil {
			return nil, err
		}
		d.UpdatedAt, _ = time.Parse(time.RFC3339Nano, ts)
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) ListAudit(ctx context.Context, limit int) ([]AuditEntry, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(
		ctx,
		`SELECT id, action, repo, target, actor, host, details, timestamp FROM audit_log ORDER BY id DESC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		var ts string
		if err := rows.Scan(&e.ID, &e.Action, &e.Repo, &e.Target, &e.Actor, &e.Host, &e.Details, &ts); err != nil {
			return nil, err
		}
		e.Timestamp, _ = time.Parse(time.RFC3339Nano, ts)
		out = append(out, e)
	}
	return out, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanLockRow(r rowScanner) (lock.Lock, error) {
	var lk lock.Lock
	var createdStr, expiresStr string
	if err := r.Scan(&lk.ID, &lk.Repo, &lk.Target, &lk.Anchor, &lk.Owner, &lk.Host, &lk.Workspace, &createdStr, &expiresStr); err != nil {
		return lock.Lock{}, err
	}
	lk.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdStr)
	if expiresStr != "" {
		if t, err := time.Parse(time.RFC3339Nano, expiresStr); err == nil {
			lk.ExpiresAt = &t
		}
	}
	return lk, nil
}

func scanReleaseRow(r rowScanner) (catalog.Release, error) {
	var rel catalog.Release
	var st, createdStr, updatedStr string
	if err := r.Scan(
		&rel.ID, &rel.IPName, &rel.Version, &rel.Repo, &rel.CommitSHA,
		&st, &rel.TreeSHA256, &rel.Notes, &rel.CreatedBy, &createdStr, &updatedStr,
	); err != nil {
		return catalog.Release{}, err
	}
	rel.State = catalog.State(st)
	rel.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdStr)
	rel.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedStr)
	return rel, nil
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
