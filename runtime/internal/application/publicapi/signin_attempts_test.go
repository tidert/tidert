package publicapi

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

func TestSignInCode_ManyWrongTriesAtOnceNeverGetMoreThanTheirShare(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "s.db")+"?_pragma=busy_timeout(5000)"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.PublicSignInCode{}); err != nil {
		t.Fatal(err)
	}
	s := New(db)
	ctx := context.Background()
	key := []byte("k")
	code, err := s.StartCode(ctx, key, "p1", "a@b.c")
	if err != nil {
		t.Fatal(err)
	}
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = s.CheckCode(ctx, key, "p1", "a@b.c", wrong)
		}()
	}
	wg.Wait()
	var row models.PublicSignInCode
	db.Where("project_id = ? AND target = ?", "p1", "a@b.c").First(&row)
	if row.Attempts != CodeAttempts {
		t.Fatalf("fifty tries sent together are counted up to the limit and no further: %d", row.Attempts)
	}
	if err := s.CheckCode(ctx, key, "p1", "a@b.c", code); err == nil {
		t.Fatal("once its tries are spent, even the right code is refused")
	}
}
