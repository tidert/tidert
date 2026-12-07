package bash

const (
	seccompArch     = 0xc00000b7
	seccompX32Guard = false
)

var seccompArchDenied = []uintptr{}
