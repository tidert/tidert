//go:build mcpintegration

package mcp

import "github.com/fluxrt/fluxrt/runtime/internal/domain/tool"

func hasTool(specs []tool.Spec, name string) bool {
	for i := range specs {
		if specs[i].Name == name {
			return true
		}
	}
	return false
}
