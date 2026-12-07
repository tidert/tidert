package main

import (
	"fmt"
	"os"

	_ "go.uber.org/automaxprocs"

	"github.com/fluxrt/fluxrt/internal/module/worker"
	"github.com/fluxrt/fluxrt/internal/pathutil"

	_ "github.com/fluxrt/fluxrt/internal/modules/appdb"
	_ "github.com/fluxrt/fluxrt/internal/modules/bash"
	_ "github.com/fluxrt/fluxrt/internal/modules/browser"
	_ "github.com/fluxrt/fluxrt/internal/modules/catalog"
	_ "github.com/fluxrt/fluxrt/internal/modules/database"
	_ "github.com/fluxrt/fluxrt/internal/modules/filesystem"
	_ "github.com/fluxrt/fluxrt/internal/modules/http"
	_ "github.com/fluxrt/fluxrt/internal/modules/imagetool"
	_ "github.com/fluxrt/fluxrt/internal/modules/lsp"
	_ "github.com/fluxrt/fluxrt/internal/modules/mcp"
	_ "github.com/fluxrt/fluxrt/internal/modules/preview"
	_ "github.com/fluxrt/fluxrt/internal/modules/previewshot"
	_ "github.com/fluxrt/fluxrt/internal/modules/rag"
	_ "github.com/fluxrt/fluxrt/internal/modules/scheduler"
	_ "github.com/fluxrt/fluxrt/internal/modules/web"
	_ "github.com/fluxrt/fluxrt/internal/modules/workspace"
)

func main() {
	pathutil.AugmentPath()
	if err := worker.Run(worker.Defaults()); err != nil {
		fmt.Fprintf(os.Stderr, "fluxrt-worker: %v\n", err)
		os.Exit(1)
	}
}
