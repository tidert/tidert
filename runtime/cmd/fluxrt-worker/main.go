package main

import (
	"fmt"
	"os"

	_ "go.uber.org/automaxprocs"

	"github.com/fluxrt/fluxrt/runtime/internal/module/worker"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/pathutil"

	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/appdb"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/bash"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/browser"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/catalog"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/database"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/filesystem"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/http"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/imagetool"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/lsp"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/mcp"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/preview"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/previewshot"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/rag"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/scheduler"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/web"
	_ "github.com/fluxrt/fluxrt/runtime/internal/modules/workspace"
)

func main() {
	pathutil.AugmentPath()
	if err := worker.Run(worker.Defaults()); err != nil {
		fmt.Fprintf(os.Stderr, "fluxrt-worker: %v\n", err)
		os.Exit(1)
	}
}
