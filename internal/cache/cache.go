package cache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/castor-eda/castor/internal/git"
)

type Store struct {
	root string
	git  *git.Client
}

func ResolveCacheDir(manifestDir string) (string, error) {
	dir := strings.TrimSpace(os.Getenv("CASTOR_CACHE_DIR"))
	if dir == "" {
		dir = strings.TrimSpace(manifestDir)
	}
	if dir == "" {
		dir = "~/.castor/cache"
	}
	if strings.HasPrefix(dir, "~/") || dir == "~" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if dir == "~" {
			dir = home
		} else {
			dir = filepath.Join(home, dir[2:])
		}
	}
	return filepath.Abs(dir)
}

func NewStore(root string, gitClient *git.Client) (*Store, error) {
	abs, err := ResolveCacheDir(root)
	if err != nil {
		return nil, err
	}
	for _, sub := range []string{"mirrors", "snapshots"} {
		if err := os.MkdirAll(filepath.Join(abs, sub), 0755); err != nil {
			return nil, err
		}
	}
	return &Store{root: abs, git: gitClient}, nil
}

func (s *Store) Root() string {
	return s.root
}

func repoHash(repoURL string) string {
	sum := sha256.Sum256([]byte(repoURL))
	return hex.EncodeToString(sum[:8])
}

func (s *Store) ResolveAndFetch(ctx context.Context, repoURL, ref string) (string, string, error) {
	key := repoHash(repoURL)
	mirrorDir := filepath.Join(s.root, "mirrors", key+".git")

	if _, err := os.Stat(mirrorDir); os.IsNotExist(err) {
		if err := s.git.CloneBare(ctx, repoURL, mirrorDir); err != nil {
			_ = os.RemoveAll(mirrorDir)
			return "", "", fmt.Errorf("clone mirror %s: %w", repoURL, err)
		}
	} else {
		if err := s.git.Fetch(ctx, mirrorDir); err != nil {
			return "", "", fmt.Errorf("fetch mirror %s: %w", repoURL, err)
		}
	}

	commitSHA, err := s.git.ResolveRef(ctx, mirrorDir, ref)
	if err != nil {
		return "", "", err
	}

	snapDir := filepath.Join(s.root, "snapshots", key, commitSHA)
	if info, err := os.Stat(snapDir); err == nil && info.IsDir() {
		return commitSHA, snapDir, nil
	}

	if err := os.MkdirAll(filepath.Dir(snapDir), 0755); err != nil {
		return "", "", err
	}
	tmpDir, err := os.MkdirTemp(filepath.Dir(snapDir), commitSHA+".tmp-*")
	if err != nil {
		return "", "", err
	}
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.RemoveAll(tmpDir)
		}
	}()

	if err := s.git.ArchiveToDir(ctx, mirrorDir, commitSHA, tmpDir); err != nil {
		return "", "", err
	}
	if err := SetDirReadOnlyFiles(tmpDir); err != nil {
		return "", "", err
	}
	if err := os.Rename(tmpDir, snapDir); err != nil {
		if info, statErr := os.Stat(snapDir); statErr == nil && info.IsDir() {
			return commitSHA, snapDir, nil
		}
		return "", "", fmt.Errorf("finalize snapshot %s: %w", snapDir, err)
	}
	cleanupTmp = false
	return commitSHA, snapDir, nil
}

func MaterializeReadOnly(snapshotDir, destDir string, skipPrefixes []string) error {
	return filepath.WalkDir(snapshotDir, func(srcPath string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(snapshotDir, srcPath)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(destDir, 0755)
		}
		relSlash := filepath.ToSlash(rel)
		for _, prefix := range skipPrefixes {
			p := strings.TrimSuffix(filepath.ToSlash(prefix), "/")
			if relSlash == p || strings.HasPrefix(relSlash, p+"/") {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}

		dstPath := filepath.Join(destDir, rel)
		if d.IsDir() {
			return os.MkdirAll(dstPath, 0755)
		}
		if d.Type()&os.ModeSymlink != 0 {
			linkTarget, err := os.Readlink(srcPath)
			if err != nil {
				return err
			}
			_ = os.Remove(dstPath)
			return os.Symlink(linkTarget, dstPath)
		}
		return linkOrCopyReadOnly(srcPath, dstPath)
	})
}

func linkOrCopyReadOnly(srcPath, dstPath string) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0755); err != nil {
		return err
	}
	_ = os.Remove(dstPath)
	if err := os.Link(srcPath, dstPath); err == nil {
		return nil
	} else if !isCrossDevice(err) {
		return err
	}
	return copyFileWithMode(srcPath, dstPath, 0444)
}

func isCrossDevice(err error) bool {
	var linkErr *os.LinkError
	if errors.As(err, &linkErr) {
		return errors.Is(linkErr.Err, syscall.EXDEV)
	}
	return errors.Is(err, syscall.EXDEV)
}

func CopyOnWriteDir(dir string) error {
	return filepath.WalkDir(dir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return os.Chmod(path, 0755)
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		tmpFile, err := os.CreateTemp(filepath.Dir(path), ".cow-*")
		if err != nil {
			return err
		}
		tmpPath := tmpFile.Name()
		cleanup := true
		defer func() {
			if cleanup {
				_ = os.Remove(tmpPath)
			}
		}()

		src, err := os.Open(path)
		if err != nil {
			_ = tmpFile.Close()
			return err
		}
		_, copyErr := io.Copy(tmpFile, src)
		closeSrcErr := src.Close()
		closeTmpErr := tmpFile.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeSrcErr != nil {
			return closeSrcErr
		}
		if closeTmpErr != nil {
			return closeTmpErr
		}
		if err := os.Chmod(tmpPath, 0644); err != nil {
			return err
		}
		if err := os.Rename(tmpPath, path); err != nil {
			return err
		}
		cleanup = false
		return nil
	})
}

func SetDirReadOnlyFiles(dir string) error {
	return SetDirReadOnlyFilesSkipping(dir, nil)
}

func SetDirReadOnlyFilesSkipping(dir string, skipPrefixes []string) error {
	return filepath.WalkDir(dir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(dir, path)
		if err == nil && rel != "." {
			relSlash := filepath.ToSlash(rel)
			for _, prefix := range skipPrefixes {
				p := strings.TrimSuffix(filepath.ToSlash(prefix), "/")
				if relSlash == p || strings.HasPrefix(relSlash, p+"/") {
					if d.IsDir() {
						return filepath.SkipDir
					}
					return nil
				}
			}
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return os.Chmod(path, 0755)
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		return os.Chmod(path, 0444)
	})
}

func copyFileWithMode(srcPath, dstPath string, mode os.FileMode) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	dst, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		return err
	}
	if err := dst.Close(); err != nil {
		return err
	}
	return os.Chmod(dstPath, mode)
}

type GCReport struct {
	CacheDir       string   `json:"cache_dir"`
	Scanned        int      `json:"scanned"`
	Removed        int      `json:"removed"`
	ReclaimedBytes int64    `json:"reclaimed_bytes"`
	DryRun         bool     `json:"dry_run"`
	RemovedPaths   []string `json:"removed_paths,omitempty"`
}

func (s *Store) GC(maxAge time.Duration, dryRun bool) (*GCReport, error) {
	snapsRoot := filepath.Join(s.root, "snapshots")
	rep := &GCReport{
		CacheDir: s.root,
		DryRun:   dryRun,
	}
	repoDirs, err := os.ReadDir(snapsRoot)
	if os.IsNotExist(err) {
		return rep, nil
	}
	if err != nil {
		return nil, err
	}

	cutoff := time.Now().Add(-maxAge)
	for _, repoEntry := range repoDirs {
		if !repoEntry.IsDir() {
			continue
		}
		repoPath := filepath.Join(snapsRoot, repoEntry.Name())
		commitDirs, err := os.ReadDir(repoPath)
		if err != nil {
			return nil, err
		}
		for _, commitEntry := range commitDirs {
			if !commitEntry.IsDir() {
				continue
			}
			rep.Scanned++
			snapPath := filepath.Join(repoPath, commitEntry.Name())
			info, err := commitEntry.Info()
			if err != nil {
				continue
			}
			if maxAge > 0 && !info.ModTime().Before(cutoff) {
				continue
			}
			size := dirSizeBytes(snapPath)
			rep.Removed++
			rep.ReclaimedBytes += size
			rep.RemovedPaths = append(rep.RemovedPaths, snapPath)
			if !dryRun {
				if err := os.RemoveAll(snapPath); err != nil {
					return nil, fmt.Errorf("remove snapshot %s: %w", snapPath, err)
				}
			}
		}
		if !dryRun {
			remaining, err := os.ReadDir(repoPath)
			if err == nil && len(remaining) == 0 {
				_ = os.Remove(repoPath)
			}
		}
	}
	sort.Strings(rep.RemovedPaths)
	return rep, nil
}

func dirSizeBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}
