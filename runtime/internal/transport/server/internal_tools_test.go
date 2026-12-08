package server

import (
	"strings"
	"testing"

	"github.com/fluxrt/fluxrt/runtime/pkg/module"

	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/filesystem"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/workspace"
)

func TestWorkspaceToolsAreAllInternal(t *testing.T) {
	var ws *module.Manifest
	mods := module.Default.Manifests()
	for i := range mods {
		if mods[i].ID == "workspace" {
			ws = &mods[i]
			break
		}
	}
	if ws == nil {
		t.Fatal("workspace module is not registered")
	}
	if len(ws.Tools) == 0 {
		t.Fatal("workspace registers no tools")
	}
	var leaked []string
	for _, s := range ws.Tools {
		if !s.Internal {
			leaked = append(leaked, s.Name)
		}
	}
	if len(leaked) > 0 {
		t.Fatalf("workspace tools missing Internal: %s", strings.Join(leaked, ", "))
	}
}

func TestInternalToolsAreHiddenFromAgents(t *testing.T) {
	acts := registryActions{Registry: module.Default}.AllRegistry()
	if len(acts) == 0 {
		t.Fatal("no actions from the default registry")
	}

	var workspaceActions, filesystemActions []string
	for _, a := range acts {
		switch a.Module {
		case "workspace":
			workspaceActions = append(workspaceActions, a.Action)
		case "filesystem":
			filesystemActions = append(filesystemActions, a.Action)
		}
	}

	if len(workspaceActions) > 0 {
		t.Errorf("workspace tools offered to agents: %s", strings.Join(workspaceActions, ", "))
	}
	if len(filesystemActions) == 0 {
		t.Error("filesystem tools must stay offered to agents")
	}
}
