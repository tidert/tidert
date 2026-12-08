package server

import (
	"github.com/fluxrt/fluxrt/runtime/internal/platform/strutil"
)

func argString(args map[string]any, k string) string { return strutil.ArgString(args, k) }

func argStrings(args map[string]any, k string) []string { return strutil.ArgStrings(args, k) }
