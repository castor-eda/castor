package lock

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var (
	ErrAlreadyLocked = errors.New("cellview already locked")
	ErrLockNotFound  = errors.New("lock not found")
	ErrNotLockOwner  = errors.New("caller does not own lock")
)

type LockConflictError struct {
	Existing Lock
}

func (e *LockConflictError) Error() string {
	return fmt.Sprintf("%s: %s held by %s on %s since %s",
		ErrAlreadyLocked.Error(),
		e.Existing.Target,
		e.Existing.Owner,
		e.Existing.Host,
		e.Existing.CreatedAt.Format(time.RFC3339),
	)
}

func (e *LockConflictError) Unwrap() error {
	return ErrAlreadyLocked
}

type Lock struct {
	ID        string     `json:"id"`
	Repo      string     `json:"repo"`
	Target    string     `json:"target"`
	Anchor    string     `json:"anchor,omitempty"`
	Owner     string     `json:"owner"`
	Host      string     `json:"host"`
	Workspace string     `json:"workspace"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

type AcquireRequest struct {
	Repo       string `json:"repo"`
	Target     string `json:"target"`
	Anchor     string `json:"anchor,omitempty"`
	Owner      string `json:"owner"`
	Host       string `json:"host"`
	Workspace  string `json:"workspace"`
	TTLSeconds int64  `json:"ttl_seconds,omitempty"`
}

type RenewRequest struct {
	Repo       string `json:"repo"`
	Target     string `json:"target"`
	Owner      string `json:"owner"`
	TTLSeconds int64  `json:"ttl_seconds"`
}

type ReleaseRequest struct {
	Repo   string `json:"repo"`
	Target string `json:"target"`
	Anchor string `json:"anchor,omitempty"`
	Owner  string `json:"owner"`
	Force  bool   `json:"force,omitempty"`
}

type Locker interface {
	Acquire(ctx context.Context, req AcquireRequest) (Lock, error)
	Release(ctx context.Context, req ReleaseRequest) error
	List(ctx context.Context, repo string) ([]Lock, error)
	Get(ctx context.Context, repo, target string) (*Lock, error)
}
