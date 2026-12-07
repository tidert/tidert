// setup2 adds a SECOND route to alias "loadtest-mock" pointing at a
// different upstream so we can test speculative race + failover.
// Same priority (0) so the picker spreads load across both.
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
	flagSlug     = flag.String("provider-slug", "loadtest_mock2", "second provider slug")
	flagUpstream = flag.String("upstream", "http://127.0.0.1:9002", "second upstream URL")
	flagCredID   = flag.String("cred-id", "00000000-0000-0000-0000-000000000002", "credential UUID")
	flagTeardown = flag.Bool("teardown", false, "remove the 2nd route")
)

func main() {
	flag.Parse()
	dsn := os.Getenv("FLUXRT_GATEWAY_DATABASE_URL")
	masterKey := os.Getenv("FLUXRT_GATEWAY_MASTER_KEY")
	if dsn == "" || (!*flagTeardown && masterKey == "") {
		fmt.Fprintln(os.Stderr, "FLUXRT_GATEWAY_DATABASE_URL + FLUXRT_GATEWAY_MASTER_KEY required")
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := db.New(ctx, dsn)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer pool.Close()
	credID := uuid.MustParse(*flagCredID)

	if *flagTeardown {
		_, _ = pool.Exec(ctx, `DELETE FROM gateway_routes WHERE credential_id = $1`, credID)
		_, _ = pool.Exec(ctx, `DELETE FROM gateway_credentials WHERE id = $1`, credID)
		_, _ = pool.Exec(ctx, `DELETE FROM gateway_providers WHERE slug = $1`, *flagSlug)
		fmt.Println("teardown complete")
		return
	}

	cipher, err := credentials.NewCipher(masterKey)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	enc, _ := cipher.Encrypt("api_key=mock2-key")

	tx, _ := pool.Begin(ctx)
	defer tx.Rollback(ctx)

	_, err = tx.Exec(ctx, `
		INSERT INTO gateway_providers (slug,name,compat,base_url,auth_type,metadata,auth_schema,archived_at,created_at,updated_at)
		VALUES ($1,$2,'openai_compat',$3,'api_key','{}'::jsonb,'{}'::jsonb,NULL,NOW(),NOW())
		ON CONFLICT (slug) DO UPDATE SET base_url=EXCLUDED.base_url, updated_at=NOW()
	`, *flagSlug, "Loadtest Mock 2", *flagUpstream)
	if err != nil {
		fmt.Fprintln(os.Stderr, "provider:", err)
		os.Exit(1)
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO gateway_credentials (id,provider_slug,label,encrypted_value,cipher_version,status,live_pool,created_at,created_by)
		VALUES ($1,$2,$3,$4,1,'active',false,NOW(),'loadtest')
		ON CONFLICT (id) DO UPDATE SET encrypted_value=EXCLUDED.encrypted_value
	`, credID, *flagSlug, "mock2 cred", enc)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cred:", err)
		os.Exit(1)
	}

	_, _ = tx.Exec(ctx, `DELETE FROM gateway_routes WHERE model_alias='loadtest-mock' AND credential_id=$1`, credID)
	_, err = tx.Exec(ctx, `
		INSERT INTO gateway_routes (id,model_alias,credential_id,provider_slug,real_model_id,compat,base_url,dispatch_headers,priority,updated_at)
		VALUES (gen_random_uuid(),'loadtest-mock',$1,$2,'mock-model','openai_compat',$3,'{}'::jsonb,0,NOW())
	`, credID, *flagSlug, *flagUpstream)
	if err != nil {
		fmt.Fprintln(os.Stderr, "route:", err)
		os.Exit(1)
	}

	if err := tx.Commit(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "commit:", err)
		os.Exit(1)
	}
	fmt.Println("2nd route added:")
	fmt.Println("  alias    = loadtest-mock")
	fmt.Println("  provider =", *flagSlug)
	fmt.Println("  upstream =", *flagUpstream)
	fmt.Println("  cred     =", credID)
	fmt.Println("  priority = 0 (same tier as 1st)")
}
