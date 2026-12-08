package appmgr

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"

	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/expr"
)

type RequiredSecretRef struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	// LLM is true when the reference sits in a brain's api_key/credential
	// field - the model-key setup flow owns that, not this generic panel.
	LLM bool `json:"llm"`
}

func requiredSecretsPath(bundleDir string) string {
	return filepath.Join(bundleDir, ".fluxrt", "required_secrets.json")
}

func writeRequiredSecretsMarker(bundleDir string, refs []expr.RefUse) error {
	seen := map[string]RequiredSecretRef{}
	for _, r := range refs {
		llm := r.Field == "api_key" || r.Field == "credential"
		if r.Namespace != "secret" && !llm {
			continue
		}
		kind := r.Namespace
		if ex, ok := seen[r.Name]; ok {
			llm = llm || ex.LLM
			if ex.Kind == "secret" {
				kind = "secret"
			}
		}
		seen[r.Name] = RequiredSecretRef{Kind: kind, Name: r.Name, LLM: llm}
	}
	out := make([]RequiredSecretRef, 0, len(seen))
	for _, v := range seen {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Name < out[j].Name
	})
	data, err := json.Marshal(out)
	if err != nil {
		return err
	}
	dir := filepath.Join(bundleDir, ".fluxrt")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return writeFileAtomic(requiredSecretsPath(bundleDir), data, 0o644)
}

// ReadRequiredSecrets reads back what writeRequiredSecretsMarker stored.
// A missing file (older install, or none found at compile time) is not an
// error - it just means an empty list.
func ReadRequiredSecrets(bundleDir string) ([]RequiredSecretRef, error) {
	data, err := os.ReadFile(requiredSecretsPath(bundleDir))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []RequiredSecretRef
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}
