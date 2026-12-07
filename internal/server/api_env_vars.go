package server

import (
	"bufio"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/go-chi/chi/v5"
)

// Build-time environment variables for the app the agent builds. They live in
// <workdir>/.env.local — the Vite convention: loaded into every build (so
// `npm run build` bakes VITE_* into dist/) and already covered by the template
// .gitignore's `*.local`, so they are NEVER pushed to GitHub. The agent builds
// with them present.

type envVar struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

func envLocalPath(wd string) string { return filepath.Join(wd, ".env.local") }

// readEnvLocal parses KEY=VALUE lines (comments/blank lines skipped), preserving
// first-seen order.
func readEnvLocal(wd string) []envVar {
	f, err := os.Open(envLocalPath(wd))
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []envVar
	seen := map[string]int{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:eq])
		v := strings.Trim(strings.TrimSpace(line[eq+1:]), `"'`)
		if i, ok := seen[k]; ok {
			out[i].Value = v
		} else {
			seen[k] = len(out)
			out = append(out, envVar{Key: k, Value: v})
		}
	}
	return out
}

var envKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// upsertEnvLocal sets key=value in .env.local, replacing an existing line in
// place and otherwise appending — comments and ordering of untouched lines are
// preserved so a human-edited file stays readable.
func upsertEnvLocal(wd, key, value string) error {
	if !envKeyRe.MatchString(key) {
		return fmt.Errorf("invalid variable name %q", key)
	}
	p := envLocalPath(wd)
	raw, _ := os.ReadFile(p)
	lines := []string{}
	if len(raw) > 0 {
		lines = strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	}
	newLine := key + "=" + value
	found := false
	for i, ln := range lines {
		t := strings.TrimSpace(ln)
		if strings.HasPrefix(t, "#") {
			continue
		}
		if eq := strings.IndexByte(t, '='); eq > 0 && strings.TrimSpace(t[:eq]) == key {
			lines[i] = newLine
			found = true
			break
		}
	}
	if !found {
		lines = append(lines, newLine)
	}
	return os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

func deleteEnvLocalVar(wd, key string) error {
	p := envLocalPath(wd)
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var kept []string
	for _, ln := range strings.Split(strings.TrimRight(string(raw), "\n"), "\n") {
		t := strings.TrimSpace(ln)
		if eq := strings.IndexByte(t, '='); eq > 0 && !strings.HasPrefix(t, "#") &&
			strings.TrimSpace(t[:eq]) == key {
			continue
		}
		kept = append(kept, ln)
	}
	if len(kept) == 0 {
		return os.Remove(p)
	}
	return os.WriteFile(p, []byte(strings.Join(kept, "\n")+"\n"), 0o600)
}

var (
	viteEnvRe = regexp.MustCompile(`import\.meta\.env\.([A-Za-z_][A-Za-z0-9_]*)`)
	procEnvRe = regexp.MustCompile(`process\.env\.([A-Za-z_][A-Za-z0-9_]*)`)
)

// A handful of Vite/framework built-ins that are always defined and must never
// be surfaced as "missing".
var envBuiltins = map[string]bool{
	"MODE": true, "BASE_URL": true, "PROD": true, "DEV": true, "SSR": true,
	"NODE_ENV": true,
}

// expectedEnvVars scans the app source for env references (import.meta.env.X /
// process.env.X) and returns the distinct names the app actually uses, so we can
// show the user which ones still need a value.
func expectedEnvVars(wd string) []string {
	set := map[string]bool{}
	_ = filepath.WalkDir(wd, func(p string, ent os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ent.IsDir() {
			switch ent.Name() {
			case "node_modules", "dist", "build", "out", ".git", "public":
				return filepath.SkipDir
			}
			return nil
		}
		switch filepath.Ext(p) {
		case ".ts", ".tsx", ".js", ".jsx", ".vue", ".svelte":
		default:
			return nil
		}
		if info, e := ent.Info(); e == nil && info.Size() > 2<<20 {
			return nil
		}
		data, e := os.ReadFile(p)
		if e != nil {
			return nil
		}
		for _, m := range viteEnvRe.FindAllStringSubmatch(string(data), -1) {
			if !envBuiltins[m[1]] {
				set[m[1]] = true
			}
		}
		for _, m := range procEnvRe.FindAllStringSubmatch(string(data), -1) {
			if !envBuiltins[m[1]] {
				set[m[1]] = true
			}
		}
		return nil
	})
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (d *Daemon) envVarsList(w http.ResponseWriter, r *http.Request) {
	wd, err := d.sessionWorkdir(r.Context(), chi.URLParam(r, "session_id"))
	if err != nil {
		writeError(w, errStatus(err), errCode(err), err.Error())
		return
	}
	if wd == "" {
		writeJSON(w, http.StatusOK, map[string]any{"vars": []envVar{}, "expected": []string{}, "missing": []string{}})
		return
	}
	vars := readEnvLocal(wd)
	have := map[string]bool{}
	for _, v := range vars {
		have[v.Key] = true
	}
	expected := expectedEnvVars(wd)
	missing := []string{}
	for _, e := range expected {
		if !have[e] {
			missing = append(missing, e)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"vars": vars, "expected": expected, "missing": missing})
}

func (d *Daemon) envVarsSet(w http.ResponseWriter, r *http.Request) {
	wd, err := d.sessionWorkdir(r.Context(), chi.URLParam(r, "session_id"))
	if err != nil {
		writeError(w, errStatus(err), errCode(err), err.Error())
		return
	}
	if wd == "" {
		writeError(w, http.StatusBadRequest, "no_workdir", "session has no workdir")
		return
	}
	var req envVar
	if err := readJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	req.Key = strings.TrimSpace(req.Key)
	if uerr := upsertEnvLocal(wd, req.Key, req.Value); uerr != nil {
		writeError(w, http.StatusBadRequest, "invalid_var", uerr.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (d *Daemon) envVarsDelete(w http.ResponseWriter, r *http.Request) {
	wd, err := d.sessionWorkdir(r.Context(), chi.URLParam(r, "session_id"))
	if err != nil {
		writeError(w, errStatus(err), errCode(err), err.Error())
		return
	}
	if wd == "" {
		writeError(w, http.StatusBadRequest, "no_workdir", "session has no workdir")
		return
	}
	if derr := deleteEnvLocalVar(wd, chi.URLParam(r, "key")); derr != nil {
		writeError(w, http.StatusInternalServerError, "delete_failed", derr.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
