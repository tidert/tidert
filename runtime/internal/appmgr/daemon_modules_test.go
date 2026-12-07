package appmgr_test

// The modules the daemon registers (cmd/fluxrtd/main.go): the built-in apps
// compile against them here exactly as they do in production.
import (
	_ "github.com/fluxrt/fluxrt/runtime/internal/connector"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/appdb"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/bash"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/browser"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/catalog"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/database"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/decide"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/filesystem"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/http"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/imagetool"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/lsp"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/mcp"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/phone"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/preview"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/previewshot"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/rag"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/scheduler"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/web"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/workspace"
)
