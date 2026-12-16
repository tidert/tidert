package backend

import (
	"strconv"

	"github.com/tidert/tidert/runtime/internal/infrastructure/embeddings/models"
)

// poolSize is how many copies of a model to load and how many threads each gets. TIDE_EMBED_SESSIONS decides when it
// is set, then the model's own size, then one copy per four processors, at most four.
func poolSize(spec models.Spec, cpus int, override string) (sessions, threads int) {
	if n, err := strconv.Atoi(override); err == nil && n > 0 {
		sessions = n
	} else if spec.Sessions > 0 {
		sessions = spec.Sessions
	} else {
		sessions = min(4, max(1, cpus/4))
	}
	threads = max(1, cpus/sessions)
	if spec.Threads > 0 {
		threads = min(threads, spec.Threads)
	}
	return sessions, threads
}
