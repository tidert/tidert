package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/internal/application/sessionstore"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

type memSessions struct {
	workdir string
}

func (m *memSessions) State(sid string) (*sessionstore.SessionState, error) {
	st := &sessionstore.SessionState{}
	// Snapshot is derived from fields; set Workdir on state directly.
	st.Workdir = m.workdir
	return st, nil
}

func (m *memSessions) AppendDurable(ctx context.Context, ev sessionstore.Event) (uint64, error) {
	return 1, nil
}

func (m *memSessions) Append(ctx context.Context, ev sessionstore.Event) (uint64, error) {
	return 1, nil
}

func TestPersistGeneratedMedia_WritesWorkdirAndReturnsRel(t *testing.T) {
	wd := t.TempDir()
	e := &Engine{Sessions: &memSessions{workdir: wd}}
	png := []byte("\x89PNG\r\nfake")
	saved := e.persistGeneratedMedia(context.Background(), TurnInput{SessionID: "s1"}, []llm.ContentPart{
		{Type: llm.ContentTypeImage, Mime: "image/png", Data: png},
	})
	if len(saved) != 1 {
		t.Fatalf("saved=%v", saved)
	}
	if !strings.HasPrefix(saved[0], "generated/image-") || !strings.HasSuffix(saved[0], ".png") {
		t.Fatalf("rel=%q", saved[0])
	}
	got, err := os.ReadFile(filepath.Join(wd, saved[0]))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(png) {
		t.Fatalf("file contents mismatch")
	}
}

func TestPersistGeneratedMedia_NoWorkdir(t *testing.T) {
	e := &Engine{Sessions: &memSessions{workdir: ""}}
	saved := e.persistGeneratedMedia(context.Background(), TurnInput{SessionID: "s1"}, []llm.ContentPart{
		{Type: llm.ContentTypeImage, Mime: "image/png", Data: []byte("x")},
	})
	if len(saved) != 0 {
		t.Fatalf("expected no save without workdir, got %v", saved)
	}
}
