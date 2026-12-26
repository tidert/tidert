package main

import (
	"os"

	"github.com/tidert/tidert/runtime/internal/entrypoint/background"
)

func main() { background.Main(os.Args[1:], background.Self{}) }
