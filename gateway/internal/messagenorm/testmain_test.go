package messagenorm

import (
	"io"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// TestMain silences zerolog during tests + benchmarks so the slow-path
// sentinel warnings (which fire when normalize exceeds 100µs — common
// when first run hits cold caches) don't drown the bench output.
//
// We restore the global logger after to be a polite citizen if other
// test packages depend on it.
func TestMain(m *testing.M) {
	orig := log.Logger
	log.Logger = zerolog.New(io.Discard)
	defer func() { log.Logger = orig }()
	m.Run()
}
