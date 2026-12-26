package store_test

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/Jonathan0823/fast-metrics-demo/internal/generator"
	"github.com/Jonathan0823/fast-metrics-demo/internal/store"
	"github.com/Jonathan0823/fast-metrics-demo/internal/testdb"
)

func TestRun(t *testing.T) {
	ctx := context.Background()
	conn, _ := testdb.New(t)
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
	if err := store.Run(ctx, conn, cfg, false, io.Discard); !errors.Is(err, store.ErrHasData) {
		t.Fatalf("second run without reset: got %v, want ErrHasData", err)
	}
	if err := store.Run(ctx, conn, cfg, true, io.Discard); err != nil {
		t.Fatalf("run with reset: %v", err)
	}

	count := func(query string) (n int) {
		t.Helper()
		if err := conn.QueryRow(ctx, query).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	if n := count("SELECT count(*) FROM readings_daily"); n != 4 {
		t.Fatalf("daily rows = %d, want 4", n)
	}
	if n := count(`SELECT count(*) FROM readings_daily
		WHERE cardinality(cpu) <> 1440 OR cardinality(memory) <> 1440 OR cardinality(response_ms) <> 1440`); n != 0 {
		t.Fatalf("%d daily rows have the wrong array length", n)
	}

	// Unnest the arrays back into rows and compare them with the raw readings.
	const unnested = `WITH slots AS (
		SELECT d.server_id,
		       (d.day::timestamp AT TIME ZONE 'UTC') + (u.n - 1) * interval '60 seconds' AS recorded_at,
		       u.cpu, u.memory, u.response_ms
		FROM readings_daily d,
		     unnest(d.cpu, d.memory, d.response_ms) WITH ORDINALITY AS u(cpu, memory, response_ms, n)
	) `
	if n := count(unnested + `SELECT count(*) FROM slots s
		FULL JOIN readings r USING (server_id, recorded_at)
		WHERE s.server_id IS NULL
		   OR (s.cpu, s.memory, s.response_ms) IS DISTINCT FROM (r.cpu, r.memory, r.response_ms)`); n != 0 {
		t.Fatalf("%d slots differ from the raw readings", n)
	}

	missing := 2*2*1440 - count("SELECT count(*) FROM readings")
	if missing == 0 {
		t.Fatal("test data has no gaps, so NULL elements were not checked")
	}
	nulls := count(unnested + "SELECT count(*) FROM slots WHERE cpu IS NULL AND memory IS NULL AND response_ms IS NULL")
	if nulls != missing {
		t.Fatalf("NULL slots = %d, missing readings = %d", nulls, missing)
	}
}
