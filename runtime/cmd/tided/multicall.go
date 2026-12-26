package main

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/tidert/tidert/runtime/internal/entrypoint/background"
	"github.com/tidert/tidert/runtime/internal/entrypoint/llmworker"
	"github.com/tidert/tidert/runtime/internal/entrypoint/toolworker"
)

const backgroundCommand = "background"

var startBackground = background.Main

func roleOf(args []string) func() {
	if len(args) == 0 {
		return nil
	}
	name := strings.TrimSuffix(filepath.Base(args[0]), ".exe")
	switch name {
	case "tide-worker":
		return toolworker.Main
	case "tide-worker-llm":
		return llmworker.Main
	case "tide-background":
		return func() { startBackground(args[1:], backgroundSelf()) }
	}
	if len(args) > 1 && args[1] == backgroundCommand {
		return func() { startBackground(args[2:], backgroundSelf()) }
	}
	return nil
}

func backgroundSelf() background.Self {
	exe, err := os.Executable()
	if err != nil {
		return background.Self{}
	}
	return background.Self{Executable: exe, Args: []string{backgroundCommand}}
}
