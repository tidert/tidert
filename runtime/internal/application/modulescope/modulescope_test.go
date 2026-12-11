package modulescope

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/db"
)

type line struct {
	ID     string `gorm:"primaryKey"`
	UserID string
	AppID  string
}

type crmContact struct {
	ID     string `gorm:"primaryKey"`
	UserID string
}

const modules = `{"sales":{"hosts":["sales.example.com"],"apps":["sales"],"tables":["crm_*"]},"workspace":{"hosts":["example.com","workspace.example.com"]}}`

func TestModuleScope_ObservingCountsWhatAFilterWouldHideAndChangesNothing(t *testing.T) {
	reg, err := Parse(modules)
	if err != nil {
		t.Fatal(err)
	}
	gdb, err := db.Open(db.Options{Driver: db.DriverSQLite, DSN: filepath.Join(t.TempDir(), "m.db"), LogLevel: "silent"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := gdb.AutoMigrate(&line{}, &crmContact{}); err != nil {
		t.Fatal(err)
	}
	gdb.Create(&line{ID: "main-bot", UserID: "awa", AppID: "sales"})
	gdb.Create(&line{ID: "agent-bot", UserID: "awa", AppID: "chat"})
	gdb.Table("crm_contacts").Create(&crmContact{ID: "c1", UserID: "awa"})
	obs := NewObserver(reg)
	if err := obs.Register(gdb); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("GET", "/api/telegram/lines", nil)
	req.Header.Set("Origin", "https://example.com")
	if got := reg.ModuleForRequest(req); got != "workspace" {
		t.Fatalf("the module comes from the page that calls: %q", got)
	}
	ws := WithModule(context.Background(), "workspace")
	var lines []line
	gdb.WithContext(ws).Where("user_id = ?", "awa").Find(&lines)
	if len(lines) != 2 {
		t.Fatalf("observing never hides anything: %v", lines)
	}
	var contacts []crmContact
	gdb.WithContext(ws).Table("crm_contacts").Find(&contacts)
	if len(contacts) != 1 {
		t.Fatalf("observing never hides anything: %v", contacts)
	}
	var rows []line
	gdb.WithContext(WithModule(context.Background(), "sales")).Find(&rows)
	gdb.Find(&rows)

	hits := obs.Drain()
	want := map[string]int64{"lines": 1, "crm_contacts": 1}
	if len(hits) != len(want) {
		t.Fatalf("only the workspace reading the business's data is noted: %+v", hits)
	}
	for _, h := range hits {
		if h.Module != "workspace" || h.Owner != "sales" || want[h.Table] != h.Rows {
			t.Fatalf("each hit says who read whose rows, and how many: %+v", hits)
		}
	}
	if len(obs.Drain()) != 0 {
		t.Fatal("a report empties the counters")
	}
}

func TestModuleScope_WithoutSettingsNothingIsWatched(t *testing.T) {
	reg, err := Parse("  ")
	if err != nil || reg != nil {
		t.Fatalf("no setting, no registry: %v %v", reg, err)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("Origin", "https://sales.example.com")
	if reg.ModuleForRequest(req) != "" {
		t.Fatal("a nil registry knows no module")
	}
	if _, err := Parse("{not json"); err == nil {
		t.Fatal("a broken setting is reported, not ignored")
	}
}
