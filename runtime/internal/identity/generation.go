package identity

import (
	"sync"
	"sync/atomic"
)

var generations sync.Map

func Generation(scope string) uint64 {
	if v, ok := generations.Load(scope); ok {
		return v.(*atomic.Uint64).Load()
	}
	return 0
}

func Touch(scope string) {
	v, _ := generations.LoadOrStore(scope, new(atomic.Uint64))
	v.(*atomic.Uint64).Add(1)
}
