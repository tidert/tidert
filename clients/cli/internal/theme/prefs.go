package theme

import (
	"encoding/json"
	"os"
	"path/filepath"
)

const prefsFile = ".fluxrt/cli.json"

type prefs struct {
	Theme string `json:"theme,omitempty"`
}

func prefsPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, prefsFile), nil
}

func Preferred() *Theme {
	path, err := prefsPath()
	if err != nil {
		return Default()
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return Default()
	}
	var p prefs
	if json.Unmarshal(b, &p) != nil || p.Theme == "" {
		return Default()
	}
	if t := Get(p.Theme); t != nil {
		return t
	}
	return Default()
}

func SavePreferred(name string) {
	path, err := prefsPath()
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	b, err := json.Marshal(prefs{Theme: name})
	if err != nil {
		return
	}
	_ = os.WriteFile(path, b, 0o600)
}
