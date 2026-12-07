// dbexec runs an ad-hoc SQL statement against the gateway's DB.
// One-shot helper for audit phases that need to nudge a row (e.g.
// give loadtest-mock a non-zero cost so global_cost_cap triggers).
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/fluxrt/fluxrt/gateway/internal/db"
)

func main() {
	sql := flag.String("sql", "", "single SQL statement to run")
	flag.Parse()
	if *sql == "" {
		fmt.Fprintln(os.Stderr, "--sql required")
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool, err := db.New(ctx, os.Getenv("FLUXRT_GATEWAY_DATABASE_URL"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer pool.Close()
	tag, err := pool.Exec(ctx, *sql)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("OK:", tag.String())
}
