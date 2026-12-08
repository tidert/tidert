package codegen

import (
	"github.com/fluxrt/fluxrt/runtime/internal/application/compiler/schema"
)

const (
	FileMagic       = "FRTC"
	FormatVersion   = uint8(2)
	CompilerVersion = "0.1.0"
)

type Header struct {
	Magic           [4]byte
	Format          uint8
	CompilerVersion string
	CompiledAt      int64
	VersionHash     string
}

type Artifact struct {
	Header     Header
	Definition *schema.AppDefinition
}
