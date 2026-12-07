package client

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

var (
	debugMu      sync.Mutex
	debugFile    *os.File
	debugInit    sync.Once
	debugEnabled bool
)

func initDebug() {
	debugEnabled = os.Getenv("FLUXRT_DEBUG") == "1"
	if !debugEnabled {
		return
	}
	tmp := os.TempDir()
	path := filepath.Join(tmp, "fluxrt-cli-debug.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		debugEnabled = false
		return
	}
	debugFile = f
	fmt.Fprintf(f, "\n=== fluxrt-cli started at %s ===\n", time.Now().Format(time.RFC3339))
}

func Debugf(format string, args ...any) {
	debugInit.Do(initDebug)
	if !debugEnabled {
		return
	}
	debugMu.Lock()
	defer debugMu.Unlock()
	if debugFile == nil {
		return
	}
	ts := time.Now().Format("15:04:05.000")
	fmt.Fprintf(debugFile, "[%s] ", ts)
	fmt.Fprintf(debugFile, format, args...)
	if len(format) == 0 || format[len(format)-1] != '\n' {
		fmt.Fprint(debugFile, "\n")
	}
}
