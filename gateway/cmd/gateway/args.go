package main

import (
	"fmt"
	"io"
	"runtime"
)

var version = "dev"

const usage = `tide-gateway runs the TideRT gateway. It takes no arguments: its settings are
TIDE_GATEWAY_* environment variables, listed at
https://tidert.dev/docs/gateway/configuration

  tide-gateway             start the gateway
  tide-gateway --version   print its version
  tide-gateway --help      print this help
`

func answerArgs(args []string, out, errOut io.Writer) (int, bool) {
	if len(args) == 0 {
		return 0, false
	}
	switch args[0] {
	case "-v", "-version", "--version", "version":
		fmt.Fprintf(out, "tide-gateway %s %s/%s\n", version, runtime.GOOS, runtime.GOARCH)
		return 0, true
	case "-h", "-help", "--help", "help":
		fmt.Fprint(out, usage)
		return 0, true
	}
	fmt.Fprintf(errOut, "tide-gateway: unknown argument %q\n\n%s", args[0], usage)
	return 2, true
}
