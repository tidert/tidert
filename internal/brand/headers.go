package brand

import "net/http"

const HeaderPrefix = "X-Runtime-"

const formerHeaderPrefix = "X-FluxRT-"

const UserHeader = "Runtime-User"

const formerUserHeader = "FluxRT-User"

func User(h http.Header) string {
	if v := h.Get(UserHeader); v != "" {
		return v
	}
	return h.Get(formerUserHeader)
}

func Header(h http.Header, name string) string {
	if v := h.Get(HeaderPrefix + name); v != "" {
		return v
	}
	return h.Get(formerHeaderPrefix + name)
}
