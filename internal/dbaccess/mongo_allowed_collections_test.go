package dbaccess

import (
	"context"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func setupMongoAllowedCollectionsFixture(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cli, err := mongo.Connect(options.Client().ApplyURI(mongoDSN()))
	if err != nil {
		t.Skipf("no mongo: %v", err)
	}
	if cli.Ping(ctx, nil) != nil {
		t.Skipf("no mongo at %s", mongoDSN())
	}
	defer cli.Disconnect(ctx)
	db := cli.Database("ragtest")
	_ = db.Collection("orders").Drop(ctx)
	_ = db.Collection("secret_payroll").Drop(ctx)
	if _, err := db.Collection("orders").InsertOne(ctx, bson.M{"_id": 1, "total": 100}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Collection("secret_payroll").InsertOne(ctx, bson.M{"_id": 1, "salary": 999999}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cli, err := mongo.Connect(options.Client().ApplyURI(mongoDSN()))
		if err != nil {
			return
		}
		defer cli.Disconnect(ctx)
		_ = cli.Database("ragtest").Collection("orders").Drop(ctx)
		_ = cli.Database("ragtest").Collection("secret_payroll").Drop(ctx)
	})
}

func TestMongoAllowedCollections_BlocksOffListCollection(t *testing.T) {
	setupMongoAllowedCollectionsFixture(t)
	ctx := context.Background()
	db, err := Open(ctx, ConnConfig{
		Kind: "mongodb", DSN: mongoDSN(),
		Security: SecurityPolicy{Mode: "read_only", AllowedTables: []string{"orders"}},
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	if _, err := db.Query(ctx, `{"collection":"secret_payroll","filter":{}}`); err == nil {
		t.Fatal("querying a collection outside allowed_tables must be rejected")
	}
}

func TestMongoAllowedCollections_PermitsListedCollection(t *testing.T) {
	setupMongoAllowedCollectionsFixture(t)
	ctx := context.Background()
	db, err := Open(ctx, ConnConfig{
		Kind: "mongodb", DSN: mongoDSN(),
		Security: SecurityPolicy{Mode: "read_only", AllowedTables: []string{"orders"}},
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	res, err := db.Query(ctx, `{"collection":"orders","filter":{}}`)
	if err != nil {
		t.Fatalf("querying an allowed collection must succeed: %v", err)
	}
	if res.RowCount != 1 {
		t.Fatalf("expected 1 row from orders, got %d", res.RowCount)
	}
}

func TestMongoAllowedCollections_SchemaHidesDisallowedCollections(t *testing.T) {
	setupMongoAllowedCollectionsFixture(t)
	ctx := context.Background()
	db, err := Open(ctx, ConnConfig{
		Kind: "mongodb", DSN: mongoDSN(), SampleValues: true,
		Security: SecurityPolicy{Mode: "read_only", AllowedTables: []string{"orders"}},
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	cat, err := db.Schema(ctx)
	if err != nil {
		t.Fatalf("schema: %v", err)
	}
	for _, tbl := range cat.Tables {
		if tbl.Name == "secret_payroll" {
			t.Fatal("Schema() disclosed a collection outside allowed_tables")
		}
	}
}

func TestMongoAllowedCollections_EmptyListMeansUnrestricted(t *testing.T) {
	setupMongoAllowedCollectionsFixture(t)
	ctx := context.Background()
	db, err := Open(ctx, ConnConfig{
		Kind: "mongodb", DSN: mongoDSN(),
		Security: SecurityPolicy{Mode: "read_only"},
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	if _, err := db.Query(ctx, `{"collection":"secret_payroll","filter":{}}`); err != nil {
		t.Fatalf("an empty allowed_tables must mean unrestricted: %v", err)
	}
}
