package lock

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/castor-eda/castor/internal/git"
)

type LFSBackend struct {
	git     *git.Client
	repoDir string
}

func NewLFSBackend(gitClient *git.Client, repoDir string) *LFSBackend {
	return &LFSBackend{
		git:     gitClient,
		repoDir: repoDir,
	}
}

func (b *LFSBackend) Acquire(ctx context.Context, req AcquireRequest) (Lock, error) {
	anchor := req.Anchor
	if anchor == "" {
		return Lock{}, fmt.Errorf("lfs backend requires anchor path for target %q", req.Target)
	}
	existing, err := b.Get(ctx, req.Repo, anchor)
	if err == nil && existing != nil {
		return Lock{}, &LockConflictError{Existing: *existing}
	}
	lfsLock, err := b.git.LFSLock(ctx, b.repoDir, anchor)
	if err != nil {
		if existing, getErr := b.Get(ctx, req.Repo, anchor); getErr == nil && existing != nil {
			return Lock{}, &LockConflictError{Existing: *existing}
		}
		return Lock{}, err
	}
	createdAt, _ := time.Parse(time.RFC3339, lfsLock.LockedAt)
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	owner := lfsLock.Owner.Name
	if owner == "" {
		owner = req.Owner
	}
	return Lock{
		ID:        lfsLock.ID,
		Repo:      req.Repo,
		Target:    req.Target,
		Anchor:    anchor,
		Owner:     owner,
		Host:      req.Host,
		Workspace: req.Workspace,
		CreatedAt: createdAt,
	}, nil
}

func (b *LFSBackend) Release(ctx context.Context, req ReleaseRequest) error {
	anchor := req.Anchor
	if anchor == "" {
		anchor = req.Target
	}
	return b.git.LFSUnlock(ctx, b.repoDir, anchor, req.Force)
}

func (b *LFSBackend) List(ctx context.Context, repo string) ([]Lock, error) {
	rawLocks, err := b.git.LFSListLocks(ctx, b.repoDir)
	if err != nil {
		return nil, err
	}
	out := make([]Lock, 0, len(rawLocks))
	for _, rl := range rawLocks {
		createdAt, _ := time.Parse(time.RFC3339, rl.LockedAt)
		target := rl.Path
		if idx := strings.LastIndex(target, "/"); idx > 0 {
			target = target[:idx]
		}
		out = append(out, Lock{
			ID:        rl.ID,
			Repo:      repo,
			Target:    target,
			Anchor:    rl.Path,
			Owner:     rl.Owner.Name,
			CreatedAt: createdAt,
		})
	}
	return out, nil
}

func (b *LFSBackend) Get(ctx context.Context, repo, targetOrAnchor string) (*Lock, error) {
	locks, err := b.List(ctx, repo)
	if err != nil {
		return nil, err
	}
	for _, l := range locks {
		if l.Target == targetOrAnchor || l.Anchor == targetOrAnchor {
			cp := l
			return &cp, nil
		}
	}
	return nil, nil
}
