package safego

import (
	"fmt"
	"log/slog"
	"runtime/debug"
)

var Reporter func(name string, recovered any, stack []byte)

func Go(name string, fn func()) {
	go Run(name, fn)
}

func Run(name string, fn func()) {
	defer Recover(name)
	fn()
}

func Recover(name string) {
	if r := recover(); r != nil {
		report(name, r)
	}
}

func RecoverErr(name string, errp *error) {
	if r := recover(); r != nil {
		report(name, r)
		if errp != nil && *errp == nil {
			*errp = fmt.Errorf("panic in %s (recovered): %v", name, r)
		}
	}
}

func Report(name string, r any) string {
	report(name, r)
	return fmt.Sprintf("internal error (panic recovered): %v", r)
}

func report(name string, r any) {
	stack := debug.Stack()
	slog.Error("safego: goroutine panicked (recovered)",
		slog.String("goroutine", name),
		slog.Any("panic", r),
		slog.String("stack", string(stack)),
	)
	if Reporter != nil {
		func() {
			defer func() { _ = recover() }()
			Reporter(name, r, stack)
		}()
	}
}
