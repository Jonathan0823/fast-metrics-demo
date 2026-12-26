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

func TestPack(t *testing.T) {
	ctx := context.Background()
	conn, _ := testdb.New(t)
	exec := func(statement string) {
		t.Helper()
		if _, err := conn.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	text := func(query string) (s string) {
		t.Helper()
		if err := conn.QueryRow(ctx, query).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}

	if err := store.Pack(ctx, conn, io.Discard); err == nil {
		t.Fatal("packed without a dataset")
	}
	if got := text("SELECT count(*)::text FROM pg_tables WHERE schemaname = current_schema()"); got != "0" {
		t.Fatalf("a failed pack created %s tables", got)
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

	// differences counts the elements that don't match readings_daily: a row or
	// length mismatch, a different missing slot, or more than half a step off.
	const differences = `SELECT count(*)::text
		FROM readings_daily d FULL JOIN readings_packed p USING (server_id, day)
		CROSS JOIN LATERAL (VALUES (d.cpu, p.cpu, 100), (d.memory, p.memory, 100),
			(d.response_ms, p.response_ms, 10)) c(reals, packed, scale)
		CROSS JOIN LATERAL generate_series(1, cardinality(c.reals)) i
		CROSS JOIN LATERAL (SELECT c.reals[i]::float8 AS value,
			('x' || encode(substring(c.packed FROM 2 * i - 1 FOR 2), 'hex'))::bit(16)::int AS bits) e
		CROSS JOIN LATERAL (SELECT CASE WHEN e.bits > 32767 THEN e.bits - 65536 ELSE e.bits END AS n) s
		WHERE p.server_id IS NULL OR d.server_id IS NULL
		   OR octet_length(c.packed) <> 2 * cardinality(c.reals)
		   OR (e.value IS NULL) <> (s.n = -32768)
		   OR abs(e.value - s.n::float8 / c.scale) > 0.5 / c.scale + 1e-9`
	if got := text(differences); got != "0" {
		t.Fatalf("after Run: %s elements differ", got)
	}

	// Pack also works on a database made before readings_packed existed, and
	// leaves every other table as it was.
	others := func() (all string) {
		t.Helper()
		for _, table := range []string{"servers", "readings", "readings_daily", "dataset"} {
			all += text("SELECT pg_relation_filenode('" + table + "')::text || ' ' || " +
				"md5(string_agg(x.xmin::text || x::text, ',' ORDER BY x::text)) FROM " + table + " x")
		}
		return all
	}
	exec("DROP TABLE readings_packed")
	before := others()
	for range 2 { // the second time replaces the rows
		if err := store.Pack(ctx, conn, io.Discard); err != nil {
			t.Fatal(err)
		}
		if got := text(differences); got != "0" {
			t.Fatalf("after Pack: %s elements differ", got)
		}
	}
	if others() != before {
		t.Fatal("Pack changed another table")
	}

	// A value that does not fit fails, and the earlier rows stay.
	packed := text("SELECT md5(string_agg(x::text, ',' ORDER BY x::text)) FROM readings_packed x")
	for _, value := range []string{"327.68", "-327.68", "-400", "'NaN'"} {
		exec("UPDATE readings_daily SET cpu[1] = " + value)
		if err := store.Pack(ctx, conn, io.Discard); err == nil {
			t.Errorf("%s was packed", value)
		}
		if text("SELECT md5(string_agg(x::text, ',' ORDER BY x::text)) FROM readings_packed x") != packed {
			t.Fatalf("%s: a failed pack changed readings_packed", value)
		}
	}
}
