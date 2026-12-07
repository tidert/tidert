package pathutil

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func AugmentPath() {
	home, _ := os.UserHomeDir()
	candidates := wellKnownDirs(home)

	sep := string(filepath.ListSeparator)
	current := os.Getenv("PATH")

	existing := make(map[string]bool, 32)
	for _, d := range filepath.SplitList(current) {
		existing[filepath.Clean(d)] = true
	}

	var extra []string
	for _, d := range candidates {
		if d == "" {
			continue
		}
		d = filepath.Clean(d)
		if existing[d] {
			continue
		}
		if _, err := os.Stat(d); err == nil {
			extra = append(extra, d)
			existing[d] = true
		}
	}
	if len(extra) == 0 {
		return
	}
	_ = os.Setenv("PATH", strings.Join(extra, sep)+sep+current)
}

func wellKnownDirs(home string) []string {
	var dirs []string

	add := func(d string) { dirs = append(dirs, d) }

	if gp := os.Getenv("GOPATH"); gp != "" {
		add(filepath.Join(gp, "bin"))
	}
	if home != "" {
		add(filepath.Join(home, "go", "bin"))
	}
	add("/usr/local/go/bin")

	if nb := os.Getenv("NVM_BIN"); nb != "" {
		add(nb)
	}
	if home != "" {
		nvmDir := os.Getenv("NVM_DIR")
		if nvmDir == "" {
			nvmDir = filepath.Join(home, ".nvm")
		}
		pattern := filepath.Join(nvmDir, "versions", "node", "*", "bin")
		if matches, err := filepath.Glob(pattern); err == nil {
			for i := len(matches) - 1; i >= 0; i-- {
				add(matches[i])
			}
		}
	}
	if home != "" {
		add(filepath.Join(home, ".npm-global", "bin"))
		add(filepath.Join(home, ".npm", "bin"))
	}

	if home != "" {
		add(filepath.Join(home, ".local", "bin"))
		pyenvRoot := os.Getenv("PYENV_ROOT")
		if pyenvRoot == "" {
			pyenvRoot = filepath.Join(home, ".pyenv")
		}
		add(filepath.Join(pyenvRoot, "shims"))
		add(filepath.Join(pyenvRoot, "bin"))
	}

	if home != "" {
		cargoHome := os.Getenv("CARGO_HOME")
		if cargoHome == "" {
			cargoHome = filepath.Join(home, ".cargo")
		}
		add(filepath.Join(cargoHome, "bin"))
	}

	if home != "" {
		rbenvRoot := os.Getenv("RBENV_ROOT")
		if rbenvRoot == "" {
			rbenvRoot = filepath.Join(home, ".rbenv")
		}
		add(filepath.Join(rbenvRoot, "shims"))
		add(filepath.Join(rbenvRoot, "bin"))
	}

	if runtime.GOOS == "darwin" {
		add("/opt/homebrew/bin")
		add("/opt/homebrew/sbin")
		add("/usr/local/bin")
		add("/usr/local/sbin")
	}

	return dirs
}
