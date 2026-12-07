package runtime

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeZip(t *testing.T, path string, files map[string][]byte) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(data)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestUnpackAttachmentZip_ExtractsSafelyOnce(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "releves.zip")
	writeZip(t, zp, map[string][]byte{
		"aout/COMPTECOURANT.pdf": []byte("%PDF"),
		"factures.xlsx":          []byte("xlsx"),
		"../evil.txt":            []byte("nope"),
		"__MACOSX/._factures":    []byte("junk"),
	})
	dest := filepath.Join(dir, unzipDirFor(zp))
	if err := unpackAttachmentZip(zp, dest); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"aout/COMPTECOURANT.pdf", "factures.xlsx"} {
		if _, err := os.Stat(filepath.Join(dest, want)); err != nil {
			t.Fatalf("%s is unpacked: %v", want, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "evil.txt")); err == nil {
		t.Fatal("an entry climbing out of the folder is never written")
	}
	if _, err := os.Stat(filepath.Join(dest, "__MACOSX")); err == nil {
		t.Fatal("macOS metadata folders are skipped")
	}
	_ = os.WriteFile(filepath.Join(dest, "factures.xlsx"), []byte("edited by the agent"), 0o644)
	if err := unpackAttachmentZip(zp, dest); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "factures.xlsx")); string(b) != "edited by the agent" {
		t.Fatal("unpacking runs once and never overwrites what the agent changed")
	}
}

func TestUnpackAttachmentZip_RefusesABomb(t *testing.T) {
	dir := t.TempDir()
	zp := filepath.Join(dir, "bomb.zip")
	writeZip(t, zp, map[string][]byte{"big.txt": bytes.Repeat([]byte("a"), int(maxUnzipBytes)+1)})
	dest := filepath.Join(dir, "bomb")
	if err := unpackAttachmentZip(zp, dest); !errors.Is(err, errUnzipTooLarge) {
		t.Fatalf("an archive past the budget is refused, got %v", err)
	}
	if _, err := os.Stat(dest); err == nil {
		t.Fatal("nothing is left behind from a refused archive")
	}
}

func TestUnzipDirFor_RecognisesArchivesByContentNotByName(t *testing.T) {
	dir := t.TempDir()
	zipped := map[string][]byte{"document.json": []byte("{}")}
	sketch := filepath.Join(dir, "Avatar Library.sketch")
	writeZip(t, sketch, zipped)
	upper := filepath.Join(dir, "A.ZIP")
	writeZip(t, upper, zipped)
	docx := filepath.Join(dir, "rapport.docx")
	writeZip(t, docx, zipped)
	notes := filepath.Join(dir, "notes.zip")
	_ = os.WriteFile(notes, []byte("not really a zip"), 0o644)
	cases := map[string]string{sketch: "Avatar Library_unpacked", upper: "A", docx: "", notes: ""}
	for path, want := range cases {
		if got := unzipDirFor(path); got != want {
			t.Errorf("%s: unpack into %q, want %q", filepath.Base(path), got, want)
		}
	}
}
