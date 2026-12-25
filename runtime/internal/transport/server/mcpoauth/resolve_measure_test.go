package mcpoauth

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/db"
	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

var watch = func() {}

func benchResolve(b *testing.B, driver, dsn string) {
	watch()
	conn, err := db.Open(db.Options{Driver: driver, DSN: dsn, LogLevel: "silent"}, nil)
	if err != nil {
		b.Fatal(err)
	}
	if err := conn.AutoMigrate(&models.Credential{}, &models.OAuthState{}, &models.OAuthClient{}); err != nil {
		b.Fatal(err)
	}
	db.TrustAbsence(conn)
	sealer, err := NewSealer(filepath.Join(b.TempDir(), "k"))
	if err != nil {
		b.Fatal(err)
	}
	s := NewService(conn, sealer)
	s.SetServerAuthLookup(func(string, string) *schema.MCPAuthConfig {
		return &schema.MCPAuthConfig{Type: "oauth2", Provider: "github", ClientID: "c"}
	})
	if err := s.tokens.Set(b.Context(), "u", "github", &Token{AccessToken: "t"}); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if ac, _, err := s.ResolveAuth(b.Context(), "u", "app", "mcp", "mcp_srv__do"); err != nil || ac == nil {
			b.Fatal(ac, err)
		}
	}
}

func BenchmarkResolveSQLite(b *testing.B) {
	benchResolve(b, db.DriverSQLite, filepath.Join(b.TempDir(), "t.db"))
}
func BenchmarkResolvePostgres(b *testing.B) {
	benchResolve(b, db.DriverPostgres, os.Getenv("TIDE_TEST_PG_DSN"))
}
