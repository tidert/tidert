package workdir

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	viteBaseRe         = regexp.MustCompile(`(?m)^\s*base\s*:`)
	viteDefineConfigRe = regexp.MustCompile(`defineConfig\s*\(\s*\{`)
	pkgBuildTscViteRe  = regexp.MustCompile(`"build"\s*:\s*"tsc[^"]*&&\s*vite build"`)
	pkgBuildViteOnlyRe = regexp.MustCompile(`"build"\s*:\s*"vite build"`)
)

// EnsureVitePreviewConfig patches common Vite scaffold mistakes that blank the
// static preview pane: missing base: './' and build scripts that run tsc before
// every vite build. Idempotent; no-op when the workdir isn't a Vite app.
func EnsureVitePreviewConfig(wd string) {
	if wd == "" {
		return
	}
	pkgPath := filepath.Join(wd, "package.json")
	pkg, err := os.ReadFile(pkgPath)
	if err != nil || !strings.Contains(string(pkg), `"vite"`) {
		return
	}
	patchedPkg := string(pkg)
	if pkgBuildTscViteRe.MatchString(patchedPkg) {
		patchedPkg = pkgBuildTscViteRe.ReplaceAllString(patchedPkg, `"build": "vite build"`)
		if !strings.Contains(patchedPkg, `"typecheck"`) {
			patchedPkg = strings.Replace(patchedPkg, `"build": "vite build"`, `"build": "vite build",
    "typecheck": "tsc -b"`, 1)
		}
		_ = os.WriteFile(pkgPath, []byte(patchedPkg), 0o644)
	} else if !pkgBuildViteOnlyRe.MatchString(patchedPkg) && strings.Contains(patchedPkg, `"build"`) {
		// leave custom build scripts alone
	}

	for _, name := range []string{"vite.config.ts", "vite.config.js", "vite.config.mts", "vite.config.mjs"} {
		cfgPath := filepath.Join(wd, name)
		raw, rerr := os.ReadFile(cfgPath)
		if rerr != nil {
			continue
		}
		s := string(raw)
		if viteBaseRe.MatchString(s) {
			return
		}
		if !viteDefineConfigRe.MatchString(s) {
			continue
		}
		s = viteDefineConfigRe.ReplaceAllString(s, "defineConfig({\n  base: './',")
		_ = os.WriteFile(cfgPath, []byte(s), 0o644)
		return
	}
}
