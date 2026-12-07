package suggest

import "github.com/fluxrt/fluxrt/internal/compiler/parse"

func init() {
	parse.SetClosestMatchHook(func(target string, pool []string) (string, bool) {
		return Closest(target, pool, 2)
	})
}
