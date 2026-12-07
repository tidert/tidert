package brand

import (
	"os"
	"strings"
	"sync"
)

const (
	defaultName        = "Agent runtime"
	defaultAuthorEmail = "agent@noreply.invalid"
)

var (
	mu          sync.RWMutex
	name        string
	authorName  string
	authorEmail string
)

func Set(brandName, gitAuthorName, gitAuthorEmail string) {
	mu.Lock()
	defer mu.Unlock()
	name, authorName, authorEmail = strings.TrimSpace(brandName), strings.TrimSpace(gitAuthorName), strings.TrimSpace(gitAuthorEmail)
}

func Name() string {
	mu.RLock()
	n := name
	mu.RUnlock()
	return first(n, os.Getenv("FLUXRT_SERVER__BRAND_NAME"), defaultName)
}

func GitAuthor() (string, string) {
	mu.RLock()
	n, e := authorName, authorEmail
	mu.RUnlock()
	return first(n, os.Getenv("FLUXRT_SERVER__GIT_AUTHOR_NAME"), Name()),
		first(e, os.Getenv("FLUXRT_SERVER__GIT_AUTHOR_EMAIL"), defaultAuthorEmail)
}

func first(vals ...string) string {
	for _, v := range vals {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}
