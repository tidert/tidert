package server

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/tidert/tidert/runtime/internal/platform/config"
)

func signingTestDaemon() *Daemon {
	d := &Daemon{}
	d.signingKeyOnce.Do(func() {
		d.signingKeyValue = bytes.Repeat([]byte{7}, 32)
	})
	return d
}

func TestSigningKey_KeepsTheKeyAlreadyOnDisk(t *testing.T) {
	root := t.TempDir()
	existing := bytes.Repeat([]byte{9}, 32)
	if err := os.WriteFile(filepath.Join(root, ".preview-secret"), []byte("0909090909090909090909090909090909090909090909090909090909090909"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &Daemon{cfg: &config.Config{Sessions: config.Sessions{Root: root}}}
	if got := d.signingKey(); !bytes.Equal(got, existing) {
		t.Fatalf("the key on disk must survive an upgrade, or every token already given out stops working: got %x", got)
	}
	fresh := &Daemon{cfg: &config.Config{Sessions: config.Sessions{Root: t.TempDir()}}}
	if len(fresh.signingKey()) != 32 || !bytes.Equal(fresh.signingKey(), fresh.signingKey()) {
		t.Fatal("a new runtime draws one 32-byte key and keeps it")
	}
}
