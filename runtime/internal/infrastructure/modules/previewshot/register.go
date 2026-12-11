package previewshot

import (
	domainmodule "github.com/tidert/tidert/runtime/internal/domain/module"
	"github.com/tidert/tidert/runtime/pkg/module"
)

func init() {
	module.MustRegister(func() domainmodule.Module { return New() })
}
