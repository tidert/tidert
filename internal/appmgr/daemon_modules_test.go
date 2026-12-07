package appmgr_test

// The modules the daemon registers (cmd/fluxrtd/main.go): the built-in apps
// compile against them here exactly as they do in production.
import (
	_ "github.com/fluxrt/fluxrt/internal/connector"
	_ "github.com/fluxrt/fluxrt/internal/modules/appdb"
	_ "github.com/fluxrt/fluxrt/internal/modules/bash"
	_ "github.com/fluxrt/fluxrt/internal/modules/browser"
	_ "github.com/fluxrt/fluxrt/internal/modules/catalog"
	_ "github.com/fluxrt/fluxrt/internal/modules/database"
	_ "github.com/fluxrt/fluxrt/internal/modules/decide"
	_ "github.com/fluxrt/fluxrt/internal/modules/filesystem"
	_ "github.com/fluxrt/fluxrt/internal/modules/http"
	_ "github.com/fluxrt/fluxrt/internal/modules/imagetool"
	_ "github.com/fluxrt/fluxrt/internal/modules/lsp"
	_ "github.com/fluxrt/fluxrt/internal/modules/mcp"
	_ "github.com/fluxrt/fluxrt/internal/modules/phone"
	_ "github.com/fluxrt/fluxrt/internal/modules/preview"
	_ "github.com/fluxrt/fluxrt/internal/modules/previewshot"
	_ "github.com/fluxrt/fluxrt/internal/modules/rag"
	_ "github.com/fluxrt/fluxrt/internal/modules/scheduler"
	_ "github.com/fluxrt/fluxrt/internal/modules/web"
	_ "github.com/fluxrt/fluxrt/internal/modules/workspace"
)
