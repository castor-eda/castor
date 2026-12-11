package git

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type ToolStatus struct {
	GitInstalled bool   `json:"git_installed"`
	GitVersion   string `json:"git_version,omitempty"`
	LFSInstalled bool   `json:"lfs_installed"`
	LFSVersion   string `json:"lfs_version,omitempty"`
}

type LFSLock struct {
	ID    string `json:"id"`
	Path  string `json:"path"`
	Owner struct {
		Name string `json:"name"`
	} `json:"owner"`
	LockedAt string `json:"locked_at"`
}

type CommitEntry struct {
	SHA      string `json:"sha"`
	ShortSHA string `json:"short_sha"`
	Author   string `json:"author"`
	Date     string `json:"date"`
	Message  string `json:"message"`
}

type Client struct{}

func NewClient() *Client {
	return &Client{}
}

func (c *Client) run(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		return stdout.String(), fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, msg)
	}
	return stdout.String(), nil
}

func (c *Client) CheckTools(ctx context.Context) ToolStatus {
	var st ToolStatus
	if out, err := c.run(ctx, "", "--version"); err == nil {
		st.GitInstalled = true
		st.GitVersion = strings.TrimSpace(out)
	}
	if out, err := c.run(ctx, "", "lfs", "version"); err == nil {
		st.LFSInstalled = true
		st.LFSVersion = strings.TrimSpace(out)
	}
	return st
}

func (c *Client) CloneBare(ctx context.Context, repoURL, destDir string) error {
	if err := os.MkdirAll(filepath.Dir(destDir), 0755); err != nil {
		return err
	}
	_, err := c.run(ctx, "", "clone", "--bare", repoURL, destDir)
	return err
}

func (c *Client) Fetch(ctx context.Context, bareDir string) error {
	_, err := c.run(ctx, bareDir, "fetch", "--prune", "origin", "+refs/heads/*:refs/heads/*", "+refs/tags/*:refs/tags/*")
	return err
}

func (c *Client) ResolveRef(ctx context.Context, repoDir, ref string) (string, error) {
	candidates := []string{
		ref + "^{commit}",
		"refs/heads/" + ref + "^{commit}",
		"refs/tags/" + ref + "^{commit}",
		"origin/" + ref + "^{commit}",
	}
	for _, cand := range candidates {
		out, err := c.run(ctx, repoDir, "rev-parse", "--verify", cand)
		if err == nil {
			return strings.TrimSpace(out), nil
		}
	}
	return "", fmt.Errorf("cannot resolve ref %q in %s", ref, repoDir)
}

func (c *Client) ArchiveToDir(ctx context.Context, bareDir, commitSHA, destDir string) error {
	cmd := exec.CommandContext(ctx, "git", "--git-dir", bareDir, "archive", "--format=tar", commitSHA)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}

	tr := tar.NewReader(stdout)
	cleanDest := filepath.Clean(destDir)
	for {
		hdr, nextErr := tr.Next()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			_ = cmd.Wait()
			return fmt.Errorf("read git archive tar: %w", nextErr)
		}
		if hdr.Name == "pax_global_header" || strings.HasPrefix(hdr.Name, "pax_global_header") {
			continue
		}
		target := filepath.Join(cleanDest, hdr.Name)
		if !strings.HasPrefix(target, cleanDest+string(filepath.Separator)) && target != cleanDest {
			_ = cmd.Wait()
			return fmt.Errorf("unsafe tar path %q", hdr.Name)
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0755); err != nil {
				_ = cmd.Wait()
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				_ = cmd.Wait()
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0444)
			if err != nil {
				_ = cmd.Wait()
				return err
			}
			if _, err := io.Copy(f, tr); err != nil {
				_ = f.Close()
				_ = cmd.Wait()
				return err
			}
			if err := f.Close(); err != nil {
				_ = cmd.Wait()
				return err
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				_ = cmd.Wait()
				return err
			}
			_ = os.Remove(target)
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				_ = cmd.Wait()
				return err
			}
		}
	}

	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("git archive %s: %w (%s)", commitSHA, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func (c *Client) CloneWorktree(ctx context.Context, repoURL, ref, destDir string) error {
	if err := os.MkdirAll(filepath.Dir(destDir), 0755); err != nil {
		return err
	}
	if _, err := c.run(ctx, "", "clone", repoURL, destDir); err != nil {
		return err
	}
	_, err := c.run(ctx, destDir, "checkout", ref)
	return err
}

func (c *Client) HeadSHA(ctx context.Context, repoDir string) (string, error) {
	out, err := c.run(ctx, repoDir, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func (c *Client) FetchOrigin(ctx context.Context, repoDir string) error {
	_, err := c.run(ctx, repoDir, "fetch", "--prune", "origin")
	return err
}

func (c *Client) RemoteRefSHA(ctx context.Context, repoDir, ref string) (string, error) {
	if err := c.FetchOrigin(ctx, repoDir); err != nil {
		return "", err
	}
	candidates := []string{
		"refs/remotes/origin/" + ref + "^{commit}",
		"refs/tags/" + ref + "^{commit}",
		ref + "^{commit}",
	}
	for _, cand := range candidates {
		if out, err := c.run(ctx, repoDir, "rev-parse", "--verify", cand); err == nil {
			return strings.TrimSpace(out), nil
		}
	}
	return "", fmt.Errorf("cannot resolve remote ref %q in %s", ref, repoDir)
}

func (c *Client) IsAncestor(ctx context.Context, repoDir, ancestorSHA, descendantSHA string) (bool, error) {
	cmd := exec.CommandContext(ctx, "git", "merge-base", "--is-ancestor", ancestorSHA, descendantSHA)
	cmd.Dir = repoDir
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

func (c *Client) CheckoutRef(ctx context.Context, repoDir, ref string) error {
	_, err := c.run(ctx, repoDir, "checkout", ref)
	return err
}

func (c *Client) FastForwardPull(ctx context.Context, repoDir, ref, commitSHA string) error {
	if _, err := c.run(ctx, repoDir, "show-ref", "--verify", "--quiet", "refs/remotes/origin/"+ref); err == nil {
		_, err := c.run(ctx, repoDir, "pull", "--ff-only", "origin", ref)
		return err
	}
	_, err := c.run(ctx, repoDir, "checkout", commitSHA)
	return err
}

func (c *Client) PullRebase(ctx context.Context, repoDir, branch string) error {
	_, err := c.run(ctx, repoDir, "pull", "--rebase", "--autostash", "origin", branch)
	return err
}

func (c *Client) StageCellView(ctx context.Context, repoDir, relDir string, trackedFiles []string) error {
	if _, err := c.run(ctx, repoDir, "add", "-u", "--", relDir); err != nil {
		return err
	}
	if len(trackedFiles) == 0 {
		return nil
	}
	args := append([]string{"add", "--"}, trackedFiles...)
	_, err := c.run(ctx, repoDir, args...)
	return err
}

func (c *Client) StatusDir(ctx context.Context, repoDir, relDir string) (string, error) {
	return c.run(ctx, repoDir, "status", "--porcelain", "--", relDir)
}

func (c *Client) IsWorkingTreeClean(ctx context.Context, repoDir string) (bool, string, error) {
	out, err := c.run(ctx, repoDir, "status", "--porcelain")
	if err != nil {
		return false, "", err
	}
	trimmed := strings.TrimSpace(out)
	return trimmed == "", trimmed, nil
}

func (c *Client) Commit(ctx context.Context, repoDir, message string) error {
	_, err := c.run(ctx, repoDir, "commit", "-m", message)
	return err
}

func (c *Client) Push(ctx context.Context, repoDir, branch string) error {
	_, err := c.run(ctx, repoDir, "push", "origin", branch)
	return err
}

func (c *Client) RestorePath(ctx context.Context, repoDir, relPath string) error {
	_, err := c.run(ctx, repoDir, "checkout", "HEAD", "--", relPath)
	if err != nil {
		return err
	}
	_, err = c.run(ctx, repoDir, "clean", "-fd", "--", relPath)
	return err
}

func (c *Client) EnsureUserIdentity(ctx context.Context, repoDir, name, email string) error {
	if _, err := c.run(ctx, repoDir, "config", "user.name", name); err != nil {
		return err
	}
	_, err := c.run(ctx, repoDir, "config", "user.email", email)
	return err
}

func (c *Client) LFSLock(ctx context.Context, repoDir, relPath string) (*LFSLock, error) {
	out, err := c.run(ctx, repoDir, "lfs", "lock", "--json", relPath)
	if err != nil {
		return nil, err
	}
	var lock LFSLock
	if jsonErr := json.Unmarshal([]byte(out), &lock); jsonErr != nil {
		return nil, fmt.Errorf("parse git lfs lock output: %w (%s)", jsonErr, out)
	}
	return &lock, nil
}

func (c *Client) LFSUnlock(ctx context.Context, repoDir, relPath string, force bool) error {
	args := []string{"lfs", "unlock"}
	if force {
		args = append(args, "--force")
	}
	args = append(args, relPath)
	_, err := c.run(ctx, repoDir, args...)
	return err
}

func (c *Client) LFSListLocks(ctx context.Context, repoDir string) ([]LFSLock, error) {
	out, err := c.run(ctx, repoDir, "lfs", "locks", "--json")
	if err != nil {
		return nil, err
	}
	var locks []LFSLock
	if strings.TrimSpace(out) == "" {
		return nil, nil
	}
	if jsonErr := json.Unmarshal([]byte(out), &locks); jsonErr != nil {
		return nil, fmt.Errorf("parse git lfs locks output: %w (%s)", jsonErr, out)
	}
	return locks, nil
}

func (c *Client) LogPath(ctx context.Context, repoDir, relPath string, limit int) ([]CommitEntry, error) {
	if limit <= 0 {
		limit = 20
	}
	out, err := c.run(ctx, repoDir, "log", fmt.Sprintf("-n%d", limit), "--format=%H%x1f%h%x1f%an%x1f%aI%x1f%s", "--", relPath)
	if err != nil {
		return nil, err
	}
	var entries []CommitEntry
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\x1f", 5)
		if len(parts) < 5 {
			continue
		}
		entries = append(entries, CommitEntry{
			SHA:      parts[0],
			ShortSHA: parts[1],
			Author:   parts[2],
			Date:     parts[3],
			Message:  parts[4],
		})
	}
	return entries, nil
}

func (c *Client) DiffStatPath(ctx context.Context, repoDir, relPath, fromRev, toRev string) (string, error) {
	args := []string{"diff", "--stat"}
	if fromRev != "" {
		args = append(args, fromRev)
		if toRev != "" {
			args = append(args, toRev)
		}
	}
	args = append(args, "--", relPath)
	return c.run(ctx, repoDir, args...)
}
