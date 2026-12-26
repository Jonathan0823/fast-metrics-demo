// Package testdb gives database tests a temporary schema of their own.
package testdb

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Jonathan0823/fast-metrics-demo/internal/store"
	"github.com/jackc/pgx/v5"
)

// New connects with search_path set to a new temporary schema only, so nothing
// here can reach the public schema. It returns the connection and the schema
// name, and drops the schema when the test ends.
func New(t *testing.T) (*pgx.Conn, string) {
	t.Helper()
	ctx := context.Background()
	config, err := pgx.ParseConfig(store.URL())
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("test_%d", time.Now().UnixNano())
	config.RuntimeParams["search_path"] = name
	config.ConnectTimeout = 3 * time.Second

	conn, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		t.Skipf("skipping: database unreachable: %v", err)
	}
	t.Cleanup(func() { conn.Close(ctx) })
	if _, err := conn.Exec(ctx, "CREATE SCHEMA "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := conn.Exec(ctx, "DROP SCHEMA "+name+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	return conn, name
}
