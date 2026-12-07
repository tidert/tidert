package previewshot

import (
	domainmodule "github.com/fluxrt/fluxrt/internal/domain/module"
	"github.com/fluxrt/fluxrt/pkg/module"
)

func init() {
	module.MustRegister(func() domainmodule.Module { return New() })
}
