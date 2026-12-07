package hostenv

import (
	"os"
	"sync/atomic"
)

type policy struct {
	all   bool
	names map[string]struct{}
}

var current atomic.Pointer[policy]

func Allow(all bool, names []string) {
	p := &policy{all: all, names: make(map[string]struct{}, len(names))}
	for _, n := range names {
		p.names[n] = struct{}{}
	}
	current.Store(p)
}

func Allowed(name string) bool {
	p := current.Load()
	if p == nil {
		return false
	}
	if p.all {
		return true
	}
	_, ok := p.names[name]
	return ok
}

func Lookup(name string) (string, bool) {
	if !Allowed(name) {
		return "", false
	}
	return os.LookupEnv(name)
}
