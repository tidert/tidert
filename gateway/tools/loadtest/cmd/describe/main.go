// describe dumps gateway_* table schemas so the setup tool can speak
// the same column names as the real DB. One-shot diagnostic.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/fluxrt/fluxrt/gateway/internal/db"
)

func main() {
	dsn := os.Getenv("FLUXRT_GATEWAY_DATABASE_URL")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool, err := db.New(ctx, dsn)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer pool.Close()

	tables := []string{"gateway_providers", "gateway_credentials", "gateway_models", "gateway_routes"}
	for _, t := range tables {
		fmt.Println("==", t)
		rows, err := pool.Query(ctx, `
			SELECT column_name, data_type, is_nullable
			FROM information_schema.columns
			WHERE table_name = $1
			ORDER BY ordinal_position
		`, t)
		if err != nil {
			fmt.Println(" ", err)
			continue
		}
		for rows.Next() {
			var name, dataType, nullable string
			_ = rows.Scan(&name, &dataType, &nullable)
			fmt.Printf("  %-30s %-30s null=%s\n", name, dataType, nullable)
		}
		rows.Close()
	}
}
