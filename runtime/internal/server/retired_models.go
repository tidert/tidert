package server

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

func swapRetiredModels(src string, retired map[string]string) (string, bool) {
	olds := make([]string, 0, len(retired))
	for old, repl := range retired {
		if strings.TrimSpace(old) != "" && strings.TrimSpace(repl) != "" && old != repl {
			olds = append(olds, old)
		}
	}
	sort.Strings(olds)
	out := src
	for _, old := range olds {
		re := regexp.MustCompile(`(\bmodel:[ \t]*["']?)` + regexp.QuoteMeta(old) + `(["']?)([ \t,}\]#\r\n]|$)`)
		out = re.ReplaceAllString(out, "${1}"+strings.TrimSpace(retired[old])+"${2}${3}")
	}
	return out, out != src
}

func (d *Daemon) retireModels(ctx context.Context) {
	if d.appMgr == nil || d.cfg == nil || len(d.cfg.Apps.RetiredModels) == 0 {
		return
	}
	retired := map[string]string{}
	for _, r := range d.cfg.Apps.RetiredModels {
		retired[strings.TrimSpace(r.From)] = strings.TrimSpace(r.To)
	}
	root, err := filepath.Abs(d.cfg.Apps.Root)
	if err != nil {
		return
	}
	backups := filepath.Join(root, ".retired-models", time.Now().UTC().Format("20060102-150405"))
	backup := func(id string, src []byte) bool {
		dir := filepath.Join(backups, id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return false
		}
		return os.WriteFile(filepath.Join(dir, "app.yaml"), src, 0o644) == nil
	}
	done := map[string]bool{}
	apps, err := d.appMgr.List(ctx, true)
	if err == nil {
		for _, a := range apps {
			rt, err := d.appMgr.Get(ctx, a.AppID)
			if err != nil || rt == nil || rt.BundleDir == "" {
				continue
			}
			path := filepath.Join(rt.BundleDir, "app.yaml")
			done[filepath.Clean(path)] = true
			src, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			out, changed := swapRetiredModels(string(src), retired)
			if !changed || !backup(a.AppID, src) {
				continue
			}
			if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
				continue
			}
			if err := d.appMgr.Reload(ctx, a.AppID); err != nil {
				_ = os.WriteFile(path, src, 0o644)
				_ = d.appMgr.Reload(ctx, a.AppID)
				if d.logger != nil {
					d.logger.Warn("retired model swap rolled back", slog.String("app", a.AppID), slog.String("err", err.Error()))
				}
				continue
			}
			d.forgetApp(a.AppID)
			if d.logger != nil {
				d.logger.Info("retired model swapped", slog.String("app", a.AppID))
			}
		}
	}
	drafts, _ := filepath.Glob(filepath.Join(root, "*", "app.yaml"))
	more, _ := filepath.Glob(filepath.Join(root, ".drafts", "*", "app.yaml"))
	owned, _ := filepath.Glob(filepath.Join(root, ".drafts", "*", "*", "app.yaml"))
	for _, path := range append(append(drafts, more...), owned...) {
		if done[filepath.Clean(path)] {
			continue
		}
		src, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		out, changed := swapRetiredModels(string(src), retired)
		id, _ := filepath.Rel(root, filepath.Dir(path))
		if !changed || !backup(id, src) {
			continue
		}
		if err := os.WriteFile(path, []byte(out), 0o644); err == nil && d.logger != nil {
			d.logger.Info("retired model swapped in draft", slog.String("draft", id))
		}
	}
}
