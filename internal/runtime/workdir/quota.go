package workdir

import (
	"os"
	"path/filepath"
	"strings"
)

const QuotaEnv = "FLUXRT_WORKDIR_QUOTA"

func quotaEnabled() bool { return strings.TrimSpace(os.Getenv(QuotaEnv)) == "1" }

func quotaRootFor(home, dir string) (string, string, bool) {
	root := canonical(filepath.Join(home, ".fluxrt", "workdirs"))
	rel, err := filepath.Rel(root, canonical(dir))
	if err != nil {
		return "", "", false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) < 2 || parts[0] == ".." || parts[0] == "." || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return root, filepath.Join(root, parts[0], parts[1]), true
}

func applyQuota(home, dir string) error {
	if !quotaEnabled() || dir == "" {
		return nil
	}
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		home = h
	}
	root, base, ok := quotaRootFor(home, dir)
	if !ok {
		return nil
	}
	return ensureQuota(root, base)
}
