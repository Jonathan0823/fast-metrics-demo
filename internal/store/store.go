// Package store loads generated readings into PostgreSQL.
package store

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Jonathan0823/fast-metrics-demo/internal/generator"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

//go:embed schema.sql
var schema string

var ErrHasData = errors.New("the database already has data; run again with -reset to replace it")

// Table names are unqualified, so the connection's search_path picks the schema.
var tables = []string{"servers", "readings", "readings_daily", "readings_packed", "dataset"}

// Run creates the tables, loads the readings and builds the daily and packed
// arrays. Progress goes to out. With reset, the tables are dropped first.
func Run(ctx context.Context, conn *pgx.Conn, cfg generator.Config, reset bool, out io.Writer) error {
	if reset {
		// The copies made by Layouts would be stale, so they go too. The
		// hypertable needs a statement of its own.
		err := exec(ctx, conn,
			"DROP TABLE IF EXISTS "+strings.Join(tables, ", ")+", "+byDay+", "+byServer,
			"DROP TABLE IF EXISTS "+timescale)
		if err != nil {
			return fmt.Errorf("reset: %w", err)
		}
	}
	if _, err := conn.Exec(ctx, schema); err != nil {
		return fmt.Errorf("schema: %w", err)
	}
	if err := checkEmpty(ctx, conn); err != nil {
		return err
	}

	stages := []struct {
		name string
		run  func() error
	}{
		{"load readings", func() error { return load(ctx, conn, cfg, out) }},
		{"primary key and analyze", func() error {
			return exec(ctx, conn,
				"ALTER TABLE readings ADD PRIMARY KEY (server_id, recorded_at)",
				"ANALYZE servers",
				"ANALYZE readings")
		}},
		{"daily arrays and analyze", func() error { return rollup(ctx, conn, cfg, out) }},
		{"packed arrays and analyze", func() error { return pack(ctx, conn, cfg.Start, cfg.End(), out) }},
	}
	total := time.Now()
	for _, stage := range stages {
		start := time.Now()
		fmt.Fprintf(out, "%s...\n", stage.name)
		if err := stage.run(); err != nil {
			return fmt.Errorf("%s: %w", stage.name, err)
		}
		fmt.Fprintf(out, "%s done in %s\n", stage.name, time.Since(start).Round(time.Millisecond))
	}

	// Written last, so this row means the load finished.
	_, err := conn.Exec(ctx, "INSERT INTO dataset VALUES ($1, $2, $3, $4, $5)",
		int(cfg.Interval/time.Second), cfg.Start, cfg.End(), cfg.Servers, cfg.Seed)
	if err != nil {
		return fmt.Errorf("dataset: %w", err)
	}
	fmt.Fprintf(out, "total time %s\n", time.Since(total).Round(time.Millisecond))
	return report(ctx, conn, out)
}

func exec(ctx context.Context, conn *pgx.Conn, statements ...string) error {
	for _, s := range statements {
		if _, err := conn.Exec(ctx, s); err != nil {
			return err
		}
	}
	return nil
}

func checkEmpty(ctx context.Context, conn *pgx.Conn) error {
	for _, table := range tables {
		var hasRows bool
		if err := conn.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM "+table+")").Scan(&hasRows); err != nil {
			return err
		}
		if hasRows {
			return ErrHasData
		}
	}
	return nil
}

// load streams the readings with COPY, one row at a time.
func load(ctx context.Context, conn *pgx.Conn, cfg generator.Config, out io.Writer) error {
	for id := 1; id <= cfg.Servers; id++ {
		_, err := conn.Exec(ctx, "INSERT INTO servers VALUES ($1, $2)", id, fmt.Sprintf("server-%02d", id))
		if err != nil {
			return err
		}
	}

	gen := generator.New(cfg)
	length := cfg.End().Sub(cfg.Start)
	nextPercent := 10
	source := pgx.CopyFromFunc(func() ([]any, error) {
		r, ok := gen.Next()
		if !ok {
			return nil, nil // no more rows
		}
		if percent := int(100 * r.Time.Sub(cfg.Start).Seconds() / length.Seconds()); percent >= nextPercent {
			fmt.Fprintf(out, "  %d%%\n", percent)
			nextPercent += 10
		}
		return []any{r.Time, r.ServerID, r.CPU, r.Memory, r.ResponseMS}, nil
	})
	_, err := conn.CopyFrom(ctx, pgx.Identifier{"readings"},
		[]string{"recorded_at", "server_id", "cpu", "memory", "response_ms"}, source)
	return err
}

// Every slot of the day is generated first, then matched with readings, so a
// missing reading becomes a NULL element. The inner query limits the join to one
// day and lets it use the primary key.
const rollupDay = `
INSERT INTO readings_daily (server_id, day, cpu, memory, response_ms)
SELECT s.id, $1::date,
       array_agg(r.cpu ORDER BY slot),
       array_agg(r.memory ORDER BY slot),
       array_agg(r.response_ms ORDER BY slot)
FROM servers s
CROSS JOIN generate_series(0, $4::int - 1) AS slot
LEFT JOIN (
    SELECT * FROM readings
    WHERE server_id = ANY (ARRAY(SELECT id FROM servers))
      AND recorded_at >= $2 AND recorded_at < $3
) r ON r.server_id = s.id
   AND r.recorded_at = $2::timestamptz + slot * make_interval(secs => $5)
GROUP BY s.id
ORDER BY s.id`

func rollup(ctx context.Context, conn *pgx.Conn, cfg generator.Config, out io.Writer) error {
	slotsPerDay := int(24 * time.Hour / cfg.Interval)
	for i := range cfg.Days {
		from := cfg.Start.AddDate(0, 0, i)
		to := from.AddDate(0, 0, 1)
		if _, err := conn.Exec(ctx, rollupDay, from, from, to, slotsPerDay, cfg.Interval.Seconds()); err != nil {
			return fmt.Errorf("%s: %w", from.Format(time.DateOnly), err)
		}
		fmt.Fprintf(out, "  day %d/%d (%s)\n", i+1, cfg.Days, from.Format(time.DateOnly))
	}
	return exec(ctx, conn, "ANALYZE readings_daily")
}

// packDay builds one day of readings_packed. A value that does not fit fails the
// cast to int2. -32768 means missing, so a reading that would round to it is
// pushed out of range too.
const packDay = `
INSERT INTO readings_packed (server_id, day, cpu, memory, response_ms)
SELECT d.server_id, d.day,
       string_agg(int2send(coalesce(CASE v.cpu WHEN -32768 THEN -32769 ELSE v.cpu END, -32768)::int2), ''::bytea ORDER BY u.slot),
       string_agg(int2send(coalesce(CASE v.memory WHEN -32768 THEN -32769 ELSE v.memory END, -32768)::int2), ''::bytea ORDER BY u.slot),
       string_agg(int2send(coalesce(CASE v.response_ms WHEN -32768 THEN -32769 ELSE v.response_ms END, -32768)::int2), ''::bytea ORDER BY u.slot)
FROM readings_daily d
CROSS JOIN LATERAL unnest(d.cpu, d.memory, d.response_ms) WITH ORDINALITY AS u(cpu, memory, response_ms, slot)
CROSS JOIN LATERAL (SELECT round(u.cpu::float8 * 100) AS cpu,
                           round(u.memory::float8 * 100) AS memory,
                           round(u.response_ms::float8 * 10) AS response_ms) v
WHERE d.day = $1
GROUP BY d.server_id, d.day`

// database is a connection or a transaction.
type database interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// pack fills readings_packed from readings_daily for the days in [start, end).
func pack(ctx context.Context, db database, start, end time.Time, out io.Writer) error {
	days := int(end.Sub(start) / (24 * time.Hour))
	for i := range days {
		day := start.UTC().AddDate(0, 0, i)
		if _, err := db.Exec(ctx, packDay, day); err != nil {
			return fmt.Errorf("%s: %w", day.Format(time.DateOnly), err)
		}
		fmt.Fprintf(out, "  day %d/%d (%s)\n", i+1, days, day.Format(time.DateOnly))
	}
	_, err := db.Exec(ctx, "ANALYZE readings_packed")
	return err
}

var errNoDataset = errors.New("there is no finished dataset to pack; run generate without -pack first")

// Pack rebuilds only readings_packed from the existing readings_daily, in one
// transaction, so a failure leaves what was there before.
func Pack(ctx context.Context, conn *pgx.Conn, out io.Writer) error {
	start := time.Now()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) // does nothing after Commit

	var from, to time.Time
	err = tx.QueryRow(ctx, "SELECT start_at, end_at FROM dataset").Scan(&from, &to)
	var pgErr *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || errors.As(err, &pgErr) && pgErr.Code == "42P01" { // no such table
		return errNoDataset
	}
	if err != nil {
		return fmt.Errorf("dataset: %w", err)
	}
	// The other tables exist, so this only creates readings_packed if needed.
	if _, err := tx.Exec(ctx, schema); err != nil {
		return fmt.Errorf("schema: %w", err)
	}
	if _, err := tx.Exec(ctx, "TRUNCATE readings_packed"); err != nil {
		return err
	}
	if err := pack(ctx, tx, from, to, out); err != nil {
		return fmt.Errorf("pack: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	fmt.Fprintf(out, "packed in %s\n", time.Since(start).Round(time.Millisecond))
	return report(ctx, conn, out)
}

// report prints row counts and sizes. "table" includes TOAST, where PostgreSQL
// keeps large values such as the daily arrays.
func report(ctx context.Context, conn *pgx.Conn, out io.Writer) error {
	fmt.Fprintf(out, "\n%-15s %12s %10s %10s %10s\n", "table", "rows", "table", "indexes", "total")
	for _, name := range tables {
		var rows int64
		var table, indexes, total string
		err := conn.QueryRow(ctx, "SELECT (SELECT count(*) FROM "+name+"),"+
			" pg_size_pretty(pg_table_size($1::text::regclass)),"+
			" pg_size_pretty(pg_indexes_size($1::text::regclass)),"+
			" pg_size_pretty(pg_total_relation_size($1::text::regclass))", name).
			Scan(&rows, &table, &indexes, &total)
		if err != nil {
			return fmt.Errorf("size of %s: %w", name, err)
		}
		fmt.Fprintf(out, "%-15s %12d %10s %10s %10s\n", name, rows, table, indexes, total)
	}
	return nil
}
