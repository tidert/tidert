package provision

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"
)

func TestWriteReg_StopsAnArchiveThatUnpacksPastItsBudget(t *testing.T) {
	dir := t.TempDir()
	remaining := int64(100)
	if err := writeReg(filepath.Join(dir, "a"), bytes.NewReader(make([]byte, 60)), 0o644, &remaining); err != nil || remaining != 40 {
		t.Fatalf("a file inside the budget is written: err=%v remaining=%d", err, remaining)
	}
	if err := writeReg(filepath.Join(dir, "b"), bytes.NewReader(make([]byte, 40)), 0o644, &remaining); err != nil || remaining != 0 {
		t.Fatalf("a file that exactly fills the budget is written: err=%v remaining=%d", err, remaining)
	}
	if err := writeReg(filepath.Join(dir, "c"), bytes.NewReader(make([]byte, 1)), 0o644, &remaining); !errors.Is(err, errTooLarge) {
		t.Fatalf("one byte past the archive budget is refused, got %v", err)
	}
}
