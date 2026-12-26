// Package store loads generated readings into PostgreSQL.
package store

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/Jonathan0823/fast-metrics-demo/internal/generator"
	"github.com/jackc/pgx/v5"
)

//go:embed schema.sql
var schema string

var ErrHasData = errors.New("the database already has data; run again with -reset to replace it")

// Table names are unqualified, so the connection's search_path picks the schema.
var tables = []string{"servers", "readings", "readings_daily", "dataset"}

// Run creates the tables, loads the readings and builds the daily arrays.
// Progress goes to out. With reset, the four tables are dropped first.
func Run(ctx context.Context, conn *pgx.Conn, cfg generator.Config, reset bool, out io.Writer) error {
	if reset {
		if _, err := conn.Exec(ctx, "DROP TABLE IF EXISTS servers, readings, readings_daily, dataset"); err != nil {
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
