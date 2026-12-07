package docstore

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const ManifestFile = "manifest.json"
const DirSuffix = ".d"

type SyncResult struct {
	DocDir       string       `json:"-"`
	ComposedPath string       `json:"composed"`
	Composed     bool         `json:"composed_ok"`
	Diagnostics  []Diagnostic `json:"diagnostics,omitempty"`
}

var docLocks sync.Map

func lockFor(dir string) *sync.Mutex {
	m, _ := docLocks.LoadOrStore(dir, &sync.Mutex{})
	return m.(*sync.Mutex)
}

func LoadManifest(dir string) (Manifest, error) {
	var m Manifest
	b, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, err
	}
	return m, nil
}

func WriteManifest(dir string, m Manifest) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, ManifestFile), b, 0o644)
}

func FindDocDir(abs string) (dir, kind string) {
	if d := abs + DirSuffix; hasManifest(d) {
		return d, "composed"
	}
	for cur := filepath.Dir(abs); ; cur = filepath.Dir(cur) {
		if strings.HasSuffix(cur, DirSuffix) && hasManifest(cur) {
			return cur, "fragment"
		}
		if parent := filepath.Dir(cur); parent == cur {
			return "", ""
		}
	}
}

func hasManifest(dir string) bool {
	fi, err := os.Stat(filepath.Join(dir, ManifestFile))
	return err == nil && !fi.IsDir()
}

func ComposedPath(docDir string) string { return strings.TrimSuffix(docDir, DirSuffix) }

func SyncFragments(docDir string) (SyncResult, error) {
	mu := lockFor(docDir)
	mu.Lock()
	defer mu.Unlock()

	res := SyncResult{DocDir: docDir, ComposedPath: ComposedPath(docDir)}
	m, err := LoadManifest(docDir)
	if err != nil {
		return res, err
	}
	composed, diags, err := Compose(m, docDir)
	res.Diagnostics = diags
	if err != nil {
		return res, err
	}
	tmp := res.ComposedPath + ".tmp"
	if werr := os.WriteFile(tmp, composed, 0o644); werr != nil {
		return res, werr
	}
	if werr := os.Rename(tmp, res.ComposedPath); werr != nil {
		return res, werr
	}
	j := LoadJournal(docDir)
	RecordComposed(j, composed, m, docDir)
	if serr := j.Save(docDir); serr != nil {
		return res, serr
	}
	_ = GenerateOverview(m, docDir)
	res.Composed = true
	return res, nil
}

func SyncComposed(composedPath string) (changed []string, err error) {
	docDir := composedPath + DirSuffix
	mu := lockFor(docDir)
	mu.Lock()
	defer mu.Unlock()

	m, err := LoadManifest(docDir)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(composedPath)
	if err != nil {
		return nil, err
	}
	j := LoadJournal(docDir)
	changed, err = Decompose(m, b, docDir, j)
	if err != nil {
		return nil, err
	}
	if serr := j.Save(docDir); serr != nil {
		return changed, serr
	}
	if len(changed) > 0 {
		_ = GenerateOverview(m, docDir)
	}
	return changed, nil
}

func ExplodeFile(composedPath string, m Manifest) error {
	docDir := composedPath + DirSuffix
	mu := lockFor(docDir)
	mu.Lock()
	defer mu.Unlock()

	b, err := os.ReadFile(composedPath)
	if err != nil {
		return err
	}
	if err := WriteManifest(docDir, m); err != nil {
		return err
	}
	j, err := Explode(m, b, docDir)
	if err != nil {
		return err
	}
	j.ComposedHash = hashRaw(b)
	if serr := j.Save(docDir); serr != nil {
		return serr
	}
	return GenerateOverview(m, docDir)
}
