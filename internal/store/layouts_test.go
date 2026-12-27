package store_test

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/Jonathan0823/fast-metrics-demo/internal/generator"
	"github.com/Jonathan0823/fast-metrics-demo/internal/store"
	"github.com/Jonathan0823/fast-metrics-demo/internal/testdb"
)

func TestLayouts(t *testing.T) {
	ctx := context.Background()
	conn, _ := testdb.New(t)
	text := func(t *testing.T, query string) (s string) {
		t.Helper()
		if err := conn.QueryRow(ctx, query).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	tables := func() string {
		return text(t, "SELECT count(*)::text FROM pg_tables WHERE schemaname = current_schema() AND tablename LIKE 'readings\\_%'")
	}

	if err := store.Layouts(ctx, conn, io.Discard); err == nil {
		t.Fatal("built without a dataset")
	}
	if got := tables(); got != "0" {
		t.Fatalf("a failed build created %s tables", got)
	}

	cfg := generator.Config{
		Start:    time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC),
		Days:     2,
		Interval: time.Minute,
		Servers:  2,
		Seed:     1,
	}
	if err := store.Run(ctx, conn, cfg, false, io.Discard); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second time replaces the tables
		if err := store.Layouts(ctx, conn, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	hasTimescale := text(t, "SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'timescaledb')::text") == "true"

	rows := func(t *testing.T, table string) string {
		return text(t, "SELECT md5(string_agg(x::text, ',' ORDER BY server_id, recorded_at)) FROM "+table+" x")
	}
	columns := func(t *testing.T, table string) string {
		return text(t, "SELECT string_agg(attname || ' ' || atttypid::regtype || ' ' || attnotnull, ',' ORDER BY attnum)"+
			" FROM pg_attribute WHERE attrelid = '"+table+"'::regclass AND attnum > 0")
	}
	for _, table := range []string{"readings_by_day", "readings_by_server", "readings_timescale"} {
		t.Run(table, func(t *testing.T) {
			if table == "readings_timescale" && !hasTimescale {
				t.Skip("the timescaledb extension is not installed")
			}
			if rows(t, table) != rows(t, "readings") || columns(t, table) != columns(t, "readings") {
				t.Fatal("rows or columns differ from readings")
			}
			if got := text(t, "SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE contype = 'p' AND conrelid = '"+
				table+"'::regclass"); got != "PRIMARY KEY (server_id, recorded_at)" {
				t.Fatalf("primary key: %s", got)
			}
		})
	}
	// Two days and two servers, so two partitions each, in arrival order.
	for _, table := range []string{"readings_by_day", "readings_by_server"} {
		if got := text(t, "SELECT count(*)::text FROM pg_partition_tree('"+table+"') WHERE isleaf"); got != "2" {
			t.Errorf("%s has %s partitions", table, got)
		}
		if got := text(t, "SELECT count(*)::text FROM (SELECT recorded_at, lag(recorded_at) OVER"+
			" (PARTITION BY tableoid ORDER BY ctid) AS before FROM "+table+") x WHERE recorded_at < before"); got != "0" {
			t.Errorf("%s: %s rows are out of order", table, got)
		}
	}
	if hasTimescale {
		// All chunks are compressed, so nothing is left in the chunks themselves.
		if got := text(t, "SELECT count(*)::text FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid"+
			" WHERE i.inhparent = 'readings_timescale'::regclass AND pg_relation_size(c.oid) > 0"); got != "0" {
			t.Errorf("%s chunks are not compressed", got)
		}
	}

	// reset drops the copies too.
	if err := store.Run(ctx, conn, cfg, true, io.Discard); err != nil {
		t.Fatal(err)
	}
	if got := tables(); got != "2" { // readings_daily and readings_packed
		t.Fatalf("after reset there are %s readings_ tables, want 2", got)
	}
}
