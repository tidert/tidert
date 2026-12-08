package config

import (
	"github.com/knadh/koanf/v2"
)

func structProvider(in any) koanf.Provider {
	return &structSrc{src: in}
}

type structSrc struct{ src any }

func (s *structSrc) ReadBytes() ([]byte, error) { return nil, nil }
func (s *structSrc) Read() (map[string]any, error) {
	return structToMap(s.src)
}
