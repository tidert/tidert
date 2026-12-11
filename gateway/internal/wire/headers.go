package wire

import "net/http"

const HeaderPrefix = "X-Runtime-"

const formerHeaderPrefix = "X-TideRT-"

func Header(h http.Header, name string) string {
	if v := h.Get(HeaderPrefix + name); v != "" {
		return v
	}
	return h.Get(formerHeaderPrefix + name)
}
