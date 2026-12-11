package main

import (
	"fmt"
	"os"

	_ "go.uber.org/automaxprocs"

	"github.com/tidert/tidert/runtime/internal/infrastructure/module/worker"
	"github.com/tidert/tidert/runtime/internal/platform/pathutil"

	_ "github.com/tidert/tidert/runtime/internal/infrastructure/modules/appdb"
	_ "github.com/tidert/tidert/runtime/internal/infrastructure/modules/bash"
	_ "github.com/tidert/tidert/runtime/internal/infrastructure/modules/browser"
	_ "github.com/tidert/tidert/runtime/internal/infrastructure/modules/catalog"
	_ "github.com/tidert/tidert/runtime/internal/infrastructure/modules/database"
	_ "github.com/tidert/tidert/runtime/internal/infrastructure/modules/filesystem"
	_ "github.com/tidert/tidert/runtime/internal/infrastructure/modules/http"
	_ "github.com/tidert/tidert/runtime/internal/infrastructure/modules/imagetool"
	_ "github.com/tidert/tidert/runtime/internal/infrastructure/modules/lsp"
	_ "github.com/tidert/tidert/runtime/internal/infrastructure/modules/mcp"
	_ "github.com/tidert/tidert/runtime/internal/infrastructure/modules/preview"
	_ "github.com/tidert/tidert/runtime/internal/infrastructure/modules/previewshot"
	_ "github.com/tidert/tidert/runtime/internal/infrastructure/modules/rag"
	_ "github.com/tidert/tidert/runtime/internal/infrastructure/modules/scheduler"
	_ "github.com/tidert/tidert/runtime/internal/infrastructure/modules/web"
	_ "github.com/tidert/tidert/runtime/internal/infrastructure/modules/workspace"
)

func main() {
	pathutil.AugmentPath()
	if err := worker.Run(worker.Defaults()); err != nil {
		fmt.Fprintf(os.Stderr, "tide-worker: %v\n", err)
		os.Exit(1)
	}
}
