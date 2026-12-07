package appmgr

import (
	"io/fs"
	"path"
	"regexp"
	"strings"
	"testing"
)

// What ships in the binary can be redistributed under this repository's
// license: no file whose own license forbids it or imposes a copyleft one.
func TestBuiltins_ShipNothingWeCannotRedistribute(t *testing.T) {
	copyleft := regexp.MustCompile(`"license":\s*"[^"]*\b(A?GPL|SSPL|BUSL)`)
	err := fs.WalkDir(builtinFS, "builtins", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name := strings.ToLower(path.Base(p))
		isLicense := strings.HasPrefix(name, "license") || strings.HasPrefix(name, "copying")
		if !isLicense && name != "package.json" {
			return nil
		}
		raw, err := fs.ReadFile(builtinFS, p)
		if err != nil {
			return err
		}
		text := string(raw)
		switch {
		case isLicense && strings.Contains(text, "Distribute, sublicense, or transfer these materials"):
			t.Errorf("%s forbids redistribution", p)
		case isLicense && strings.Contains(text, "GNU AFFERO GENERAL PUBLIC LICENSE"):
			t.Errorf("%s is AGPL", p)
		case name == "package.json" && copyleft.MatchString(text):
			t.Errorf("%s declares a copyleft license", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Every skill a built-in app offers is in its bundle.
func TestBuiltins_EverySkillIsInTheBundle(t *testing.T) {
	skillPath := regexp.MustCompile(`(?m)^\s+path: (skills/\S+\.md)\s*$`)
	apps, err := fs.ReadDir(builtinFS, "builtins")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, app := range apps {
		manifest, err := fs.ReadFile(builtinFS, path.Join("builtins", app.Name(), "app.yaml"))
		if err != nil {
			continue
		}
		for _, m := range skillPath.FindAllStringSubmatch(string(manifest), -1) {
			found++
			if _, err := fs.Stat(builtinFS, path.Join("builtins", app.Name(), m[1])); err != nil {
				t.Errorf("%s offers %s, which is not in its bundle", app.Name(), m[1])
			}
		}
	}
	if found == 0 {
		t.Skip("no builtin offers a skill")
	}
}
