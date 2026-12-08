package previewshot

import (
	domainmodule "github.com/fluxrt/fluxrt/runtime/internal/domain/module"
	"github.com/fluxrt/fluxrt/runtime/pkg/module"
)

func init() {
	module.MustRegister(func() domainmodule.Module { return New() })
}
