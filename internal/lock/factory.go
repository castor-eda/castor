package lock

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/castor-eda/castor/internal/git"
	"github.com/castor-eda/castor/internal/manifest"
)

func NewLocker(cfg manifest.LockBackendConfig, wsDir, repoDir string, gitClient *git.Client) (Locker, error) {
	switch cfg.Type {
	case "", manifest.BackendLocal:
		storePath := cfg.Path
		if storePath == "" {
			storePath = filepath.Join(wsDir, ".castor", "locks.json")
		}
		return NewLocalBackend(storePath), nil
	case manifest.BackendLFS:
		if repoDir == "" {
			return nil, fmt.Errorf("lfs lock backend requires an editable repository directory")
		}
		return NewLFSBackend(gitClient, repoDir), nil
	case manifest.BackendServer:
		token := cfg.Token
		if token == "" {
			token = os.Getenv("CASTOR_TOKEN")
		}
		adminToken := cfg.AdminToken
		if adminToken == "" {
			adminToken = os.Getenv("CASTOR_ADMIN_TOKEN")
		}
		return NewHTTPBackend(cfg.URL, token, adminToken), nil
	default:
		return nil, fmt.Errorf("unsupported lock backend %q", cfg.Type)
	}
}
