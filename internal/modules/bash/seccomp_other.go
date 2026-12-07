//go:build !linux || !(amd64 || arm64)

package bash

import "errors"

func seccompProgram() ([]byte, error) {
	return nil, errors.New("no syscall filter for this platform")
}
