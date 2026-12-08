package rag

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// sofficeBin finds a LibreOffice binary (soffice or libreoffice), or "".
func sofficeBin() string {
	for _, name := range []string{"soffice", "libreoffice"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

// extractViaSoffice converts a legacy/other office file (.doc/.ppt/.xls/.rtf/
// .odt/.ods/.odp/.epub) to plain text with LibreOffice headless, in the worker.
// Returns "" (with a clear error) when LibreOffice isn't installed, so the caller
// can tell the user rather than store an empty doc. Bounded so a hung soffice
// can't wedge the worker.
func extractViaSoffice(data []byte, ext string) (string, error) {
	bin := sofficeBin()
	if bin == "" {
		return "", fmt.Errorf("this file type (%s) needs LibreOffice, which isn't installed on the server", ext)
	}
	dir, err := os.MkdirTemp("", "kboffice-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)

	src := filepath.Join(dir, "in"+ext)
	if err := os.WriteFile(src, data, 0o600); err != nil {
		return "", err
	}
	profile := filepath.Join(dir, "profile") // isolated profile so parallel runs don't clash

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin,
		"--headless", "--norestore", "--nolockcheck",
		"-env:UserInstallation=file://"+profile,
		"--convert-to", "txt:Text", "--outdir", dir, src)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("rag: libreoffice convert %s: %w: %s", ext, err, string(out))
	}
	outPath := filepath.Join(dir, "in.txt")
	b, err := os.ReadFile(outPath)
	if err != nil {
		return "", fmt.Errorf("rag: libreoffice produced no text for %s", ext)
	}
	return string(b), nil
}
