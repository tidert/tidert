package main

import (
	"fmt"
	"os"

	_ "go.uber.org/automaxprocs"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/module/worker"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/pathutil"

	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/appdb"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/bash"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/browser"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/catalog"
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/database"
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
	_ "github.com/fluxrt/fluxrt/runtime/internal/infrastructure/modules/workspace"
)

func main() {
	pathutil.AugmentPath()
	if err := worker.Run(worker.Defaults()); err != nil {
		fmt.Fprintf(os.Stderr, "fluxrt-worker: %v\n", err)
		os.Exit(1)
	}
}
