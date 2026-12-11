package manifest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

var (
	ErrCyclicDependency = errors.New("cyclic IP dependency detected")
	ErrVersionConflict  = errors.New("IP version conflict detected")
)

type Materializer interface {
	ResolveAndFetch(ctx context.Context, repo, ref string) (commitSHA string, snapshotDir string, err error)
}

type Resolver struct {
	mat Materializer
}

func NewResolver(mat Materializer) *Resolver {
	return &Resolver{mat: mat}
}

func (r *Resolver) Resolve(ctx context.Context, root *Manifest) (*Lockfile, error) {
	if err := root.Validate(); err != nil {
		return nil, err
	}

	resolved := make(map[string]ResolvedIP)
	seenLibs := make(map[string]string)
	visiting := make(map[string]bool)

	var visit func(ip IPSpec, parent string, chain []string) error
	visit = func(ip IPSpec, parent string, chain []string) error {
		if visiting[ip.Name] {
			return fmt.Errorf("%w: %s -> %s", ErrCyclicDependency, strings.Join(chain, " -> "), ip.Name)
		}

		commit, snapDir, err := r.mat.ResolveAndFetch(ctx, ip.Repo, ip.Ref)
		if err != nil {
			return fmt.Errorf("resolve ip %q (%s@%s): %w", ip.Name, ip.Repo, ip.Ref, err)
		}

		if existing, ok := resolved[ip.Name]; ok {
			if existing.Repo != ip.Repo || existing.Commit != commit {
				return fmt.Errorf(
					"%w: ip %q requested as %s@%s (%s) by %s, conflicts with %s@%s (%s)",
					ErrVersionConflict,
					ip.Name,
					ip.Repo,
					ip.Ref,
					commit,
					parent,
					existing.Repo,
					existing.Ref,
					existing.Commit,
				)
			}
			return nil
		}

		for _, lib := range ip.Libraries {
			if prev, dup := seenLibs[lib.Name]; dup {
				return fmt.Errorf("duplicate library %q across %q and %q", lib.Name, prev, ip.Name)
			}
			seenLibs[lib.Name] = ip.Name
		}

		visiting[ip.Name] = true
		nextChain := append(append([]string(nil), chain...), ip.Name)

		libsCopy := make([]LibrarySpec, len(ip.Libraries))
		copy(libsCopy, ip.Libraries)
		sort.Slice(libsCopy, func(i, j int) bool {
			return libsCopy[i].Name < libsCopy[j].Name
		})

		resolved[ip.Name] = ResolvedIP{
			Name:      ip.Name,
			Repo:      ip.Repo,
			Ref:       ip.Ref,
			Commit:    commit,
			Mode:      ip.Mode,
			MinState:  ip.MinState,
			ParentIP:  parent,
			Libraries: libsCopy,
		}

		subPath := ip.Submanifest
		if subPath == "" {
			subPath = "castor.yaml"
		}
		fullSubPath := filepath.Join(snapDir, subPath)
		if _, statErr := os.Stat(fullSubPath); statErr == nil {
			subManifest, loadErr := LoadManifest(fullSubPath)
			if loadErr != nil {
				delete(visiting, ip.Name)
				return fmt.Errorf("load submanifest for %q: %w", ip.Name, loadErr)
			}
			for _, child := range subManifest.IPs {
				if err := visit(child, ip.Name, nextChain); err != nil {
					delete(visiting, ip.Name)
					return err
				}
			}
		}

		delete(visiting, ip.Name)
		return nil
	}

	for _, ip := range root.IPs {
		if err := visit(ip, "", []string{root.Project}); err != nil {
			return nil, err
		}
	}

	ips := make([]ResolvedIP, 0, len(resolved))
	for _, rIP := range resolved {
		ips = append(ips, rIP)
	}
	sort.Slice(ips, func(i, j int) bool {
		return ips[i].Name < ips[j].Name
	})

	return &Lockfile{
		Version:     1,
		Project:     root.Project,
		GeneratedAt: time.Now().UTC(),
		IPs:         ips,
	}, nil
}
