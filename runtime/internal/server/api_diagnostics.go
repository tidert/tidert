package server

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/ports"
)

var diagnosableExts = map[string]bool{
	".go": true, ".py": true, ".pyi": true,
	".ts": true, ".tsx": true, ".js": true, ".jsx": true, ".mjs": true, ".cjs": true,
	".rs": true, ".tex": true, ".bib": true,
}

const maxDiagnoseFilesPerPush = 60

func (d *Daemon) pushDiagnostics(ctx context.Context, root string, changed []string) {
	if d.rt == nil || d.bus == nil || root == "" || len(changed) == 0 {
		return
	}
	state, err := d.sessionStore.State(root)
	if err != nil {
		return
	}
	state.RLock()
	wd := state.Workdir
	state.RUnlock()
	if wd == "" {
		return
	}

	n := 0
	for _, rel := range changed {
		if rel == "" || !diagnosableExts[strings.ToLower(filepath.Ext(rel))] {
			continue
		}
		if n >= maxDiagnoseFilesPerPush {
			break
		}
		n++
		abs := filepath.Join(wd, filepath.FromSlash(rel))
		emitFileDiagnostics(ctx, d.rt, root, rel, d.lspDiagnose(ctx, abs))
	}
}

func emitFileDiagnostics(ctx context.Context, rt ports.RealtimeServer, root, rel string, items []map[string]any) {
	if rt == nil || root == "" || rel == "" {
		return
	}
	if len(items) == 0 {
		_ = rt.Emit(ctx, bridgeNamespace, "session:"+root, "event", map[string]any{
			"type":       "preview:resource_deleted",
			"session_id": root,
			"channel":    "diagnostics",
			"id":         rel,
		})
		return
	}
	_ = rt.Emit(ctx, bridgeNamespace, "session:"+root, "event", map[string]any{
		"type":       "preview:resource_set",
		"session_id": root,
		"channel":    "diagnostics",
		"id":         rel,
		"payload": map[string]any{
			"items":        items,
			"source_label": "lsp",
		},
	})
}

func (d *Daemon) lspDiagnose(ctx context.Context, abs string) []map[string]any {
	raw, _ := json.Marshal(map[string]any{"path": abs})
	res, err := d.bus.Call(ctx, "lsp", "notify_change", raw)
	if err != nil || !res.Success {
		return nil
	}
	b, err := json.Marshal(res.Data)
	if err != nil {
		return nil
	}
	var out struct {
		Diagnostics []map[string]any `json:"diagnostics"`
	}
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	return out.Diagnostics
}
