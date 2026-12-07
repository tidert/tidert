package runtime

import (
	"archive/zip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	maxUnzipBytes int64 = 512 << 20
	maxUnzipFiles       = 2000
)

var errUnzipTooLarge = errors.New("archive too large to unpack")

var zipBasedDocuments = map[string]bool{
	".docx": true, ".xlsx": true, ".pptx": true, ".xlsm": true, ".docm": true, ".pptm": true,
	".odt": true, ".ods": true, ".odp": true, ".epub": true,
}

func unzipDirFor(path string) string {
	name := filepath.Base(path)
	ext := strings.ToLower(filepath.Ext(name))
	if zipBasedDocuments[ext] || !isZipFile(path) {
		return ""
	}
	base := strings.TrimSuffix(name, filepath.Ext(name))
	if ext == ".zip" {
		return base
	}
	if base == "" {
		base = name
	}
	return base + "_unpacked"
}

func isZipFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 4)
	if _, err := io.ReadFull(f, head); err != nil {
		return false
	}
	return string(head) == "PK\x03\x04"
}

func unpackAttachmentZip(zipPath, destDir string) error {
	if _, err := os.Stat(destDir); err == nil {
		return nil
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()
	if len(zr.File) > maxUnzipFiles {
		return errUnzipTooLarge
	}
	var declared uint64
	for _, f := range zr.File {
		declared += f.UncompressedSize64
		if declared > uint64(maxUnzipBytes) {
			return errUnzipTooLarge
		}
	}
	tmp := destDir + ".unpacking"
	_ = os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return err
	}
	remaining := maxUnzipBytes
	for _, f := range zr.File {
		if err := unpackEntry(f, tmp, &remaining); err != nil {
			_ = os.RemoveAll(tmp)
			return err
		}
	}
	return os.Rename(tmp, destDir)
}

func unpackEntry(f *zip.File, root string, remaining *int64) error {
	name := filepath.FromSlash(f.Name)
	if filepath.IsAbs(name) || strings.HasPrefix(f.Name, "/") || strings.HasPrefix(f.Name, `\`) {
		return nil
	}
	clean := filepath.Clean(name)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || strings.HasPrefix(filepath.Base(clean), "__MACOSX") || strings.Contains(clean, "__MACOSX"+string(filepath.Separator)) {
		return nil
	}
	target := filepath.Join(root, clean)
	if rel, err := filepath.Rel(root, target); err != nil || strings.HasPrefix(rel, "..") {
		return nil
	}
	mode := f.Mode()
	if mode&os.ModeSymlink != 0 {
		return nil
	}
	if f.FileInfo().IsDir() {
		return os.MkdirAll(target, 0o755)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	n, err := io.CopyN(out, rc, *remaining+1)
	*remaining -= n
	if cerr := out.Close(); err == nil || err == io.EOF {
		err = cerr
	}
	if *remaining < 0 {
		return errUnzipTooLarge
	}
	if err == io.EOF {
		return nil
	}
	return err
}
