package suggest

import "github.com/tidert/tidert/runtime/internal/application/compiler/parse"

func init() {
	parse.SetClosestMatchHook(func(target string, pool []string) (string, bool) {
		return Closest(target, pool, 2)
	})
}
