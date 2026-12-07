package goshell

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

//go:embed busybox.exe
var busyboxBin []byte

var (
	bbOnce sync.Once
	bbDir  string
)

var appletName = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*$`)

func busyboxDir() string {
	bbOnce.Do(extractBusybox)
	return bbDir
}

func extractBusybox() {
	sum := sha256.Sum256(busyboxBin)
	ver := hex.EncodeToString(sum[:6])

	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	dir := filepath.Join(base, "fluxrt", "busybox", ver)
	bb := filepath.Join(dir, "busybox.exe")
	ready := filepath.Join(dir, ".ready")

	if _, e := os.Stat(ready); e == nil {
		bbDir = dir
		return
	}
	if e := os.MkdirAll(dir, 0o755); e != nil {
		return
	}
	if fi, e := os.Stat(bb); e != nil || fi.Size() != int64(len(busyboxBin)) {
		tmp := filepath.Join(dir, fmt.Sprintf(".bb-%d.tmp", os.Getpid()))
		if e := os.WriteFile(tmp, busyboxBin, 0o755); e != nil {
			return
		}
		if e := os.Rename(tmp, bb); e != nil {
			_ = os.Remove(tmp)
			if fi, se := os.Stat(bb); se != nil || fi.Size() != int64(len(busyboxBin)) {
				return
			}
		}
	}

	for _, name := range listApplets(bb) {
		if name == "busybox" || !appletName.MatchString(name) {
			continue
		}
		link := filepath.Join(dir, name+".exe")
		if _, e := os.Stat(link); e == nil {
			continue
		}
		if os.Link(bb, link) != nil {
			_ = os.WriteFile(link, busyboxBin, 0o755)
		}
	}
	_ = os.WriteFile(ready, nil, 0o644)
	bbDir = dir
}

func listApplets(p string) []string {
	out, err := exec.Command(p, "--list").Output()
	if err != nil {
		return nil
	}
	var names []string
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		if n := strings.TrimSpace(sc.Text()); n != "" {
			names = append(names, n)
		}
	}
	return names
}
