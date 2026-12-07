// setup inserts the gateway DB rows that route `model: loadtest-mock`
// at the local mock upstream. Required before running the harness
// against the gateway. Uses the gateway's own cipher so the encrypted
// credential value is valid.
//
// Usage:
//
//	FLUXRT_GATEWAY_DATABASE_URL=... FLUXRT_GATEWAY_MASTER_KEY=... \
//	    go run ./tools/loadtest/cmd/setup
//
// Run again to refresh (rows are idempotent UPSERTs). Run
// `go run ./tools/loadtest/cmd/setup --teardown` to remove them.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/google/uuid"

	"github.com/fluxrt/fluxrt/gateway/internal/credentials"
	"github.com/fluxrt/fluxrt/gateway/internal/db"
)

var (
	flagTeardown = flag.Bool("teardown", false, "remove loadtest mock rows")
	flagUpstream = flag.String("upstream", "http://127.0.0.1:9001", "mock upstream base URL")
	flagCredID   = flag.String("cred-id", "00000000-0000-0000-0000-000000000001", "credential UUID")
)

func main() {
	flag.Parse()

	dsn := os.Getenv("FLUXRT_GATEWAY_DATABASE_URL")
	if dsn == "" {
		fmt.Fprintln(os.Stderr, "FLUXRT_GATEWAY_DATABASE_URL not set")
		os.Exit(1)
	}
	masterKey := os.Getenv("FLUXRT_GATEWAY_MASTER_KEY")
	if masterKey == "" && !*flagTeardown {
		fmt.Fprintln(os.Stderr, "FLUXRT_GATEWAY_MASTER_KEY not set")
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	pool, err := db.New(ctx, dsn)
	if err != nil {
		fmt.Fprintf(os.Stderr, "db connect: %v\n", err)
		os.Exit(1)
	}
	defer pool.Close()

	credID, err := uuid.Parse(*flagCredID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "bad cred id: %v\n", err)
		os.Exit(1)
	}

	if *flagTeardown {
		teardown(ctx, pool, credID)
		return
	}

	cipher, err := credentials.NewCipher(masterKey)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cipher init: %v\n", err)
		os.Exit(1)
	}

	// The mock server doesn't validate the key, so any plaintext works.
	// We follow the canonical "api_key=value" payload format the
	// gateway expects.
	encrypted, err := cipher.Encrypt("api_key=mock-key")
	if err != nil {
		fmt.Fprintf(os.Stderr, "encrypt: %v\n", err)
		os.Exit(1)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "begin: %v\n", err)
		os.Exit(1)
	}
	defer tx.Rollback(ctx)

	// Provider. metadata + auth_schema are NOT NULL jsonb in this schema.
	if _, err := tx.Exec(ctx, `
		INSERT INTO gateway_providers (
		    slug, name, compat, base_url, auth_type,
		    metadata, auth_schema, archived_at, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, '{}'::jsonb, '{}'::jsonb, NULL, NOW(), NOW())
		ON CONFLICT (slug) DO UPDATE
		   SET name = EXCLUDED.name,
		       compat = EXCLUDED.compat,
		       base_url = EXCLUDED.base_url,
		       auth_type = EXCLUDED.auth_type,
		       archived_at = NULL,
		       updated_at = NOW()
	`, "loadtest_mock", "Loadtest Mock", "openai_compat", *flagUpstream, "api_key"); err != nil {
		fmt.Fprintf(os.Stderr, "provider upsert: %v\n", err)
		os.Exit(1)
	}

	// Credential. Schema uses cipher_version + live_pool, no updated_at.
	if _, err := tx.Exec(ctx, `
		INSERT INTO gateway_credentials (
		    id, provider_slug, label, encrypted_value, cipher_version,
		    status, live_pool, created_at, created_by
		)
		VALUES ($1, $2, $3, $4, 1, 'active', false, NOW(), 'loadtest')
		ON CONFLICT (id) DO UPDATE
		   SET encrypted_value = EXCLUDED.encrypted_value,
		       cipher_version = EXCLUDED.cipher_version,
		       status = 'active'
	`, credID, "loadtest_mock", "loadtest mock key", encrypted); err != nil {
		fmt.Fprintf(os.Stderr, "credential upsert: %v\n", err)
		os.Exit(1)
	}

	// Model. is_custom + metadata are NOT NULL.
	if _, err := tx.Exec(ctx, `
		INSERT INTO gateway_models (
		    alias, provider_slug, real_model_id,
		    cost_per_1k_input_tokens, cost_per_1k_output_tokens,
		    cost_per_1k_cache_read_tokens, cost_per_1k_cache_write_tokens,
		    cost_per_minute_audio, token_multiplier,
		    max_context_tokens, is_custom, metadata,
		    archived_at, created_at, updated_at
		)
		VALUES ($1, $2, $3, 0, 0, 0, 0, 0, 1, 32768, true, '{}'::jsonb, NULL, NOW(), NOW())
		ON CONFLICT (alias) DO UPDATE
		   SET provider_slug = EXCLUDED.provider_slug,
		       real_model_id = EXCLUDED.real_model_id,
		       archived_at = NULL,
		       updated_at = NOW()
	`, "loadtest-mock", "loadtest_mock", "mock-model"); err != nil {
		fmt.Fprintf(os.Stderr, "model upsert: %v\n", err)
		os.Exit(1)
	}

	// Route. Has its own UUID + compat + dispatch_headers jsonb.
	if _, err := tx.Exec(ctx, `
		DELETE FROM gateway_routes
		WHERE model_alias = $1 AND credential_id = $2
	`, "loadtest-mock", credID); err != nil {
		fmt.Fprintf(os.Stderr, "route purge: %v\n", err)
		os.Exit(1)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO gateway_routes (
		    id, model_alias, credential_id, provider_slug, real_model_id,
		    compat, base_url, dispatch_headers, priority, updated_at
		)
		VALUES (
		    gen_random_uuid(), $1, $2, $3, $4,
		    'openai_compat', $5, '{}'::jsonb, 0, NOW()
		)
	`, "loadtest-mock", credID, "loadtest_mock", "mock-model", *flagUpstream); err != nil {
		fmt.Fprintf(os.Stderr, "route insert: %v\n", err)
		os.Exit(1)
	}

	if err := tx.Commit(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "commit: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("loadtest mock route ready:")
	fmt.Println("  alias       = loadtest-mock")
	fmt.Println("  provider    = loadtest_mock")
	fmt.Println("  upstream    =", *flagUpstream)
	fmt.Println("  credential  =", credID)
	fmt.Println()
	fmt.Println("Restart gateway or POST /admin/diag/refresh-cache to pick up the new route.")
}

func teardown(ctx context.Context, pool *db.Pool, credID uuid.UUID) {
	tx, _ := pool.Begin(ctx)
	defer tx.Rollback(ctx)
	_, _ = tx.Exec(ctx, `DELETE FROM gateway_routes WHERE model_alias = 'loadtest-mock'`)
	_, _ = tx.Exec(ctx, `DELETE FROM gateway_models WHERE alias = 'loadtest-mock'`)
	_, _ = tx.Exec(ctx, `DELETE FROM gateway_credentials WHERE id = $1`, credID)
	_, _ = tx.Exec(ctx, `DELETE FROM gateway_providers WHERE slug = 'loadtest_mock'`)
	if err := tx.Commit(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "teardown commit: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("loadtest mock route removed")
}
