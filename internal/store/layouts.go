package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The copies of readings in other layouts, to compare reads. The hypertable is
// kept apart, as TimescaleDB can't drop one together with other tables.
const (
	byDay     = "readings_by_day"
	byServer  = "readings_by_server"
	timescale = "readings_timescale"
)

var errNoLayoutData = errors.New("there is no finished dataset to copy; run generate without -layouts first")

// Layouts drops and rebuilds the copies of readings: partitioned by day,
// partitioned by server, and a compressed hypertable if TimescaleDB is there.
// Each table is built in one transaction, so a failure leaves what was there
// before.
func Layouts(ctx context.Context, conn *pgx.Conn, out io.Writer) error {
	begin := time.Now()

	var from, to time.Time
	err := conn.QueryRow(ctx, "SELECT start_at, end_at FROM dataset").Scan(&from, &to)
	var pgErr *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || errors.As(err, &pgErr) && pgErr.Code == "42P01" { // no such table
		return errNoLayoutData
	}
	if err != nil {
		return fmt.Errorf("dataset: %w", err)
	}
	rows, err := conn.Query(ctx, "SELECT id FROM servers ORDER BY id")
	if err != nil {
		return err
	}
	servers, err := pgx.CollectRows(rows, pgx.RowTo[int32])
	if err != nil {
		return fmt.Errorf("servers: %w", err)
	}
	// The schema of the extension's functions, which may not be in search_path.
	var extension string
	err = conn.QueryRow(ctx, `SELECT n.nspname FROM pg_extension e
		JOIN pg_namespace n ON n.oid = e.extnamespace WHERE e.extname = 'timescaledb'`).Scan(&extension)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("extensions: %w", err)
	}

	// Partition names and bounds come only from dates and ints.
	days := []string{"CREATE TABLE " + byDay + " (LIKE readings) PARTITION BY RANGE (recorded_at)"}
	for day := from.UTC().Truncate(24 * time.Hour); day.Before(to); day = day.AddDate(0, 0, 1) {
		days = append(days, fmt.Sprintf("CREATE TABLE %s_%s PARTITION OF %s FOR VALUES FROM ('%s 00:00+00') TO ('%s 00:00+00')",
			byDay, day.Format("20060102"), byDay, day.Format(time.DateOnly), day.AddDate(0, 0, 1).Format(time.DateOnly)))
	}
	if err := build(ctx, conn, out, byDay, days, nil); err != nil {
		return fmt.Errorf("%s: %w", byDay, err)
	}

	ids := []string{"CREATE TABLE " + byServer + " (LIKE readings) PARTITION BY LIST (server_id)"}
	for _, id := range servers {
		ids = append(ids, fmt.Sprintf("CREATE TABLE %s_%d PARTITION OF %s FOR VALUES IN (%d)", byServer, id, byServer, id))
	}
	if err := build(ctx, conn, out, byServer, ids, nil); err != nil {
		return fmt.Errorf("%s: %w", byServer, err)
	}

	names := []string{"readings", byDay, byServer}
	functions := pgx.Identifier{extension}.Sanitize()
	if extension == "" {
		fmt.Fprintf(out, "skipping %s: the timescaledb extension is not installed\n", timescale)
		if _, err := conn.Exec(ctx, "DROP TABLE IF EXISTS "+timescale); err != nil {
			return err
		}
	} else {
		create := []string{
			"CREATE TABLE " + timescale + " (LIKE readings)",
			"SELECT " + functions + ".create_hypertable('" + timescale + "', 'recorded_at', create_default_indexes => false)",
		}
		compressAll := func(tx pgx.Tx) error { return compress(ctx, tx, functions, out) }
		if err := build(ctx, conn, out, timescale, create, compressAll); err != nil {
			return fmt.Errorf("%s: %w", timescale, err)
		}
		names = append(names, timescale)
	}

	fmt.Fprintf(out, "layouts built in %s\n", time.Since(begin).Round(time.Millisecond))
	return reportLayouts(ctx, conn, functions, names, out)
}

// build replaces one table: create makes it empty, then it gets the readings
// and the primary key, and finish, if set, runs last. VACUUM can't run inside
// the transaction, so it follows.
func build(ctx context.Context, conn *pgx.Conn, out io.Writer, name string, create []string, finish func(pgx.Tx) error) error {
	start := time.Now()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) // does nothing after Commit

	stage := func(stage string, statements ...string) error {
		fmt.Fprintf(out, "%s: %s...\n", name, stage)
		for _, s := range statements {
			if _, err := tx.Exec(ctx, s); err != nil {
				return fmt.Errorf("%s: %w", stage, err)
			}
		}
		return nil
	}
	if err := stage("create", append([]string{"DROP TABLE IF EXISTS " + name}, create...)...); err != nil {
		return err
	}
	// A synchronized scan may start in the middle of readings; without it the
	// rows are copied in the order they arrived.
	err = stage("load", "SET LOCAL synchronize_seqscans = off", "INSERT INTO "+name+" SELECT * FROM readings")
	if err != nil {
		return err
	}
	if err := stage("primary key", "ALTER TABLE "+name+" ADD PRIMARY KEY (server_id, recorded_at)"); err != nil {
		return err
	}
	if finish != nil {
		if err := finish(tx); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s: vacuum and analyze...\n", name)
	if _, err := conn.Exec(ctx, "VACUUM ANALYZE "+name); err != nil {
		return fmt.Errorf("vacuum: %w", err)
	}
	fmt.Fprintf(out, "%s done in %s\n", name, time.Since(start).Round(time.Millisecond))
	return nil
}

// compress turns on compression for the hypertable and compresses every chunk.
// functions is the quoted schema of the extension.
func compress(ctx context.Context, tx pgx.Tx, functions string, out io.Writer) error {
	_, err := tx.Exec(ctx, "ALTER TABLE "+timescale+" SET (timescaledb.compress,"+
		" timescaledb.compress_segmentby = 'server_id', timescaledb.compress_orderby = 'recorded_at')")
	if err != nil {
		return fmt.Errorf("compression settings: %w", err)
	}
	rows, err := tx.Query(ctx, "SELECT c::text FROM "+functions+".show_chunks('"+timescale+"') c")
	if err != nil {
		return err
	}
	chunks, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("chunks: %w", err)
	}
	for i, chunk := range chunks {
		fmt.Fprintf(out, "  compress chunk %d/%d\n", i+1, len(chunks))
		if _, err := tx.Exec(ctx, "SELECT "+functions+".compress_chunk($1::text::regclass)", chunk); err != nil {
			return fmt.Errorf("compress %s: %w", chunk, err)
		}
	}
	return nil
}

// reportLayouts prints rows and total size, with indexes. A partitioned table is
// the sum of its partitions; a hypertable also has its chunks elsewhere.
func reportLayouts(ctx context.Context, conn *pgx.Conn, functions string, names []string, out io.Writer) error {
	fmt.Fprintf(out, "\n%-20s %12s %10s\n", "table", "rows", "total")
	for _, name := range names {
		size := "(SELECT sum(pg_total_relation_size(relid)) FROM pg_partition_tree($1::text::regclass))"
		switch name {
		case "readings": // not partitioned, so it has no partition tree
			size = "pg_total_relation_size($1::text::regclass)"
		case timescale:
			size = functions + ".hypertable_size($1::text::regclass)"
		}
		var rows int64
		var total string
		err := conn.QueryRow(ctx, "SELECT (SELECT count(*) FROM "+name+"), pg_size_pretty("+size+")", name).
			Scan(&rows, &total)
		if err != nil {
			return fmt.Errorf("size of %s: %w", name, err)
		}
		fmt.Fprintf(out, "%-20s %12d %10s\n", name, rows, total)
	}
	return nil
}
