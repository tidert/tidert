package validate

import (
	"fmt"
	"regexp"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/diagnostic"
)

var clientToolName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,47}$`)

// checkClientTools: ui.client_tools become tools the model calls by name, so a
// bad name or schema must fail at compile time, not when the model calls it.
func (v *validator) checkClientTools() {
	if v.def.UI == nil {
		return
	}
	seen := map[string]bool{}
	for i, t := range v.def.UI.ClientTools {
		path := fmt.Sprintf("ui.client_tools.%d", i)
		if !clientToolName.MatchString(t.Name) {
			v.errf(diagnostic.CodeBadRegex, path+".name",
				"%s.name %q: lowercase letters, digits and _ only, starting with a letter (48 max)", path, t.Name)
		} else if seen[t.Name] {
			v.errf(diagnostic.CodeDuplicateID, path+".name", "%s.name %q is declared twice", path, t.Name)
		}
		seen[t.Name] = true
		if t.Description == "" {
			v.errf(diagnostic.CodeMissingRequired, path+".description",
				"%s.description is required: it is how the agent knows when to call it", path)
		}
		if t.Parameters != nil {
			if typ, _ := t.Parameters["type"].(string); typ != "object" {
				v.errf(diagnostic.CodeWrongType, path+".parameters",
					"%s.parameters must be a JSON schema with type: object", path)
			}
		}
		if t.Timeout < 0 || t.Timeout > 600 {
			v.errf(diagnostic.CodeOutOfRange, path+".timeout", "%s.timeout must be between 1 and 600 seconds", path)
		}
		if t.Display && t.Timeout != 0 {
			v.warnf(diagnostic.CodeModeFieldMisuse, path+".timeout",
				"%s.timeout is ignored with display: true (the call returns at once)", path)
		}
	}
}
