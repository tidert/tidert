package appmgr_test

// The modules the daemon registers (cmd/fluxrtd/main.go): the built-in apps
// compile against them here exactly as they do in production.
import (
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/connector"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/appdb"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/bash"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/browser"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/catalog"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/database"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/decide"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/filesystem"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/http"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/imagetool"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/lsp"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/mcp"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/preview"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/previewshot"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/rag"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/scheduler"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/web"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/whatsapp"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/workspace"
)
