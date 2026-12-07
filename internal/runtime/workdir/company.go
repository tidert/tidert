package workdir

import (
	"os"
	"path/filepath"
	"strings"
)

func CompanyAssetsDir(home, userID string) string {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return ""
	}
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		home = h
	}
	return filepath.Join(home, ".fluxrt", "workdirs", "_company", safeSeg(userID))
}
