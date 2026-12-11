package lock

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"time"
)

type LocalBackend struct {
	filePath string
}

func NewLocalBackend(filePath string) *LocalBackend {
	return &LocalBackend{filePath: filePath}
}

func (b *LocalBackend) withLock(fn func(locks []Lock) ([]Lock, bool, error)) error {
	if err := os.MkdirAll(filepath.Dir(b.filePath), 0755); err != nil {
		return err
	}
	lockHandlePath := b.filePath + ".flock"
	lf, err := os.OpenFile(lockHandlePath, os.O_CREATE|os.O_RDWR, 0644)
	if err != nil {
		return err
	}
	defer lf.Close()

	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer func() { _ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN) }()

	var locks []Lock
	if raw, readErr := os.ReadFile(b.filePath); readErr == nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, &locks); err != nil {
			return fmt.Errorf("parse local lock store: %w", err)
		}
	}

	updated, dirty, err := fn(locks)
	if err != nil {
		return err
	}
	if !dirty {
		return nil
	}

	raw, err := json.MarshalIndent(updated, "", "  ")
	if err != nil {
		return err
	}
	tmp := b.filePath + ".tmp"
	if err := os.WriteFile(tmp, raw, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, b.filePath)
}

func (b *LocalBackend) Acquire(_ context.Context, req AcquireRequest) (Lock, error) {
	var acquired Lock
	err := b.withLock(func(locks []Lock) ([]Lock, bool, error) {
		for _, existing := range locks {
			if existing.Repo == req.Repo && existing.Target == req.Target {
				return nil, false, &LockConflictError{Existing: existing}
			}
		}
		acquired = Lock{
			ID:        randomID(),
			Repo:      req.Repo,
			Target:    req.Target,
			Anchor:    req.Anchor,
			Owner:     req.Owner,
			Host:      req.Host,
			Workspace: req.Workspace,
			CreatedAt: time.Now().UTC(),
		}
		locks = append(locks, acquired)
		return locks, true, nil
	})
	return acquired, err
}

func (b *LocalBackend) Release(_ context.Context, req ReleaseRequest) error {
	return b.withLock(func(locks []Lock) ([]Lock, bool, error) {
		idx := -1
		for i, l := range locks {
			if l.Repo == req.Repo && l.Target == req.Target {
				idx = i
				break
			}
		}
		if idx == -1 {
			return nil, false, ErrLockNotFound
		}
		if !req.Force && locks[idx].Owner != req.Owner {
			return nil, false, fmt.Errorf("%w: held by %s", ErrNotLockOwner, locks[idx].Owner)
		}
		locks = append(locks[:idx], locks[idx+1:]...)
		return locks, true, nil
	})
}

func (b *LocalBackend) List(_ context.Context, repo string) ([]Lock, error) {
	var out []Lock
	err := b.withLock(func(locks []Lock) ([]Lock, bool, error) {
		for _, l := range locks {
			if repo == "" || l.Repo == repo {
				out = append(out, l)
			}
		}
		return nil, false, nil
	})
	sort.Slice(out, func(i, j int) bool {
		return out[i].Target < out[j].Target
	})
	return out, err
}

func (b *LocalBackend) Get(_ context.Context, repo, target string) (*Lock, error) {
	var found *Lock
	err := b.withLock(func(locks []Lock) ([]Lock, bool, error) {
		for _, l := range locks {
			if l.Repo == repo && l.Target == target {
				cp := l
				found = &cp
				break
			}
		}
		return nil, false, nil
	})
	return found, err
}

func randomID() string {
	var buf [8]byte
	_, _ = rand.Read(buf[:])
	return hex.EncodeToString(buf[:])
}
