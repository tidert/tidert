package expr

import (
	"fmt"

	"github.com/tidert/tidert/runtime/internal/platform/hostenv"
)

func SecretResolver(table map[string]string) Resolver {
	return ResolverFunc(func(path []string) (string, error) {
		if len(path) != 1 {
			return "", fmt.Errorf("secret: expected single key, got %v", path)
		}
		if v, ok := table[path[0]]; ok {
			return v, nil
		}
		if v, ok := hostenv.Lookup(path[0]); ok {
			return v, nil
		}
		return "{{secret." + path[0] + "}}", nil
	})
}
