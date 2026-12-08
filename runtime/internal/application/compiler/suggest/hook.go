package suggest

import "github.com/fluxrt/fluxrt/runtime/internal/application/compiler/parse"

func init() {
	parse.SetClosestMatchHook(func(target string, pool []string) (string, bool) {
		return Closest(target, pool, 2)
	})
}
