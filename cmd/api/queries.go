package main

import (
	"context"
	"errors"
	"time"

	"github.com/Jonathan0823/fast-metrics-demo/internal/lttb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// queries is the whitelist of metrics. SQL is written out in full, so nothing
// from a request is ever put into a query string.
var queries = map[string]struct {
	raw, daily, packed string
	// Like raw, from the copies of readings in other layouts.
	byDay, byServer, timescale string
	scale                      float32 // of the packed values
}{
	"cpu": {
		raw:       "SELECT recorded_at, cpu FROM readings WHERE server_id = $1 AND recorded_at >= $2 AND recorded_at < $3 ORDER BY recorded_at",
		daily:     "SELECT day, cpu FROM readings_daily WHERE server_id = $1 AND day >= $2 AND day <= $3 ORDER BY day",
		packed:    "SELECT day, cpu FROM readings_packed WHERE server_id = $1 AND day >= $2 AND day <= $3 ORDER BY day",
		byDay:     "SELECT recorded_at, cpu FROM readings_by_day WHERE server_id = $1 AND recorded_at >= $2 AND recorded_at < $3 ORDER BY recorded_at",
		byServer:  "SELECT recorded_at, cpu FROM readings_by_server WHERE server_id = $1 AND recorded_at >= $2 AND recorded_at < $3 ORDER BY recorded_at",
		timescale: "SELECT recorded_at, cpu FROM readings_timescale WHERE server_id = $1 AND recorded_at >= $2 AND recorded_at < $3 ORDER BY recorded_at",
		scale:     100,
	},
	"memory": {
		raw:       "SELECT recorded_at, memory FROM readings WHERE server_id = $1 AND recorded_at >= $2 AND recorded_at < $3 ORDER BY recorded_at",
		daily:     "SELECT day, memory FROM readings_daily WHERE server_id = $1 AND day >= $2 AND day <= $3 ORDER BY day",
		packed:    "SELECT day, memory FROM readings_packed WHERE server_id = $1 AND day >= $2 AND day <= $3 ORDER BY day",
		byDay:     "SELECT recorded_at, memory FROM readings_by_day WHERE server_id = $1 AND recorded_at >= $2 AND recorded_at < $3 ORDER BY recorded_at",
		byServer:  "SELECT recorded_at, memory FROM readings_by_server WHERE server_id = $1 AND recorded_at >= $2 AND recorded_at < $3 ORDER BY recorded_at",
		timescale: "SELECT recorded_at, memory FROM readings_timescale WHERE server_id = $1 AND recorded_at >= $2 AND recorded_at < $3 ORDER BY recorded_at",
		scale:     100,
	},
	"response_ms": {
		raw:       "SELECT recorded_at, response_ms FROM readings WHERE server_id = $1 AND recorded_at >= $2 AND recorded_at < $3 ORDER BY recorded_at",
		daily:     "SELECT day, response_ms FROM readings_daily WHERE server_id = $1 AND day >= $2 AND day <= $3 ORDER BY day",
		packed:    "SELECT day, response_ms FROM readings_packed WHERE server_id = $1 AND day >= $2 AND day <= $3 ORDER BY day",
		byDay:     "SELECT recorded_at, response_ms FROM readings_by_day WHERE server_id = $1 AND recorded_at >= $2 AND recorded_at < $3 ORDER BY recorded_at",
		byServer:  "SELECT recorded_at, response_ms FROM readings_by_server WHERE server_id = $1 AND recorded_at >= $2 AND recorded_at < $3 ORDER BY recorded_at",
		timescale: "SELECT recorded_at, response_ms FROM readings_timescale WHERE server_id = $1 AND recorded_at >= $2 AND recorded_at < $3 ORDER BY recorded_at",
		scale:     10,
	},
}

// readRaw reads one row per reading. It also returns the number of rows. query
// selects the time and one column of readings or of a copy of it.
func readRaw(ctx context.Context, pool *pgxpool.Pool, query string, p metricsParams, interval time.Duration) ([]lttb.Point, int, error) {
	rows, err := pool.Query(ctx, query, p.server, p.from, p.to)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	points := make([]lttb.Point, 0, p.to.Sub(p.from)/interval+1)
	var at time.Time
	var value float32
	for rows.Next() {
		if err := rows.Scan(&at, &value); err != nil {
			return nil, 0, err
		}
		points = append(points, lttb.Point{Time: at.Unix(), Value: value})
	}
	return points, len(points), rows.Err()
}

// readLayout is readRaw from a copy of readings, which may not have been built.
func readLayout(ctx context.Context, pool *pgxpool.Pool, query string, p metricsParams, interval time.Duration) ([]lttb.Point, int, error) {
	points, rows, err := readRaw(ctx, pool, query, p, interval)
	if noTable(err) {
		err = errNotBuilt
	}
	return points, rows, err
}

// readDaily reads one row per day and works out each reading's time from its
// position in the array. It returns the same points as readRaw.
func readDaily(ctx context.Context, pool *pgxpool.Pool, p metricsParams, interval time.Duration) ([]lttb.Point, int, error) {
	firstDay, lastDay := days(p)
	rows, err := pool.Query(ctx, queries[p.metric].daily, p.server, firstDay, lastDay)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	points := make([]lttb.Point, 0, p.to.Sub(p.from)/interval+1)
	count := 0
	var date time.Time
	// pgtype.Float4 is a value with a Valid flag (false for NULL), so decoding
	// needs no pointer per element.
	var values pgtype.FlatArray[pgtype.Float4]
	for rows.Next() {
		if err := rows.Scan(&date, &values); err != nil {
			return nil, 0, err
		}
		count++

		first, end := daySlots(p, date, interval, len(values))
		for i := first; i < end; i++ {
			if values[i].Valid {
				at := date.Add(time.Duration(i) * interval)
				points = append(points, lttb.Point{Time: at.Unix(), Value: values[i].Float32})
			}
		}
	}
	return points, count, rows.Err()
}

// days is the first and last day that the range touches.
func days(p metricsParams) (first, last time.Time) {
	const day = 24 * time.Hour
	return p.from.Truncate(day), p.to.Add(-time.Microsecond).Truncate(day) // to is excluded
}

// daySlots is the positions [first, end) of a day's array that lie in the range.
// It trims the first and last day.
func daySlots(p metricsParams, date time.Time, interval time.Duration, length int) (first, end int) {
	// slot(t) is the first array position at or after t.
	slot := func(t time.Time) int {
		offset := max(t.Sub(date), 0)
		return min(int((offset+interval-1)/interval), length)
	}
	return slot(p.from), slot(p.to)
}

// readStream reads the same days as readDaily, but downsamples while it reads
// and never holds the whole range. query selects the day and one column, which
// decode understands. It returns the picked points, the number of
// rows and the number of readings in the range.
func readStream(ctx context.Context, pool *pgxpool.Pool, p metricsParams, interval time.Duration, query string, decode decoder) ([]lttb.Point, int, int, error) {
	firstDay, lastDay := days(p)
	rows, err := pool.Query(ctx, query, p.server, firstDay, lastDay)
	if err != nil {
		return nil, 0, 0, err
	}
	defer rows.Close()

	// A range with at most lttbPoints slots is sent whole, as in lttb mode.
	var all []lttb.Point
	var stream *lttb.Stream
	keep := func(point lttb.Point) { all = append(all, point) }
	if p.to.Sub(p.from) > lttbPoints*interval {
		stream = lttb.NewStream(p.from, p.to, lttbPoints)
		keep = stream.Add
	}

	count, read := 0, 0
	var date time.Time
	slots := func(length int) (int, int) { return daySlots(p, date, interval, length) }
	add := func(i int, value float32) {
		read++
		keep(lttb.Point{Time: date.Add(time.Duration(i) * interval).Unix(), Value: value})
	}
	for rows.Next() {
		if err := rows.Scan(&date, nil); err != nil { // the column is decoded below
			return nil, 0, 0, err
		}
		if rows.FieldDescriptions()[1].Format != pgtype.BinaryFormatCode {
			return nil, 0, 0, errors.New("the column did not arrive in binary format")
		}
		// These bytes are only valid until the next call of rows.Next.
		if err := decode(rows.RawValues()[1], slots, add); err != nil {
			return nil, 0, 0, err
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return nil, 0, 0, err
	}
	if stream != nil {
		all = stream.Finish()
	}
	return all, count, read, nil
}

// readPacked is readStream from readings_packed. A database made before that
// table existed has to be packed first.
func readPacked(ctx context.Context, pool *pgxpool.Pool, p metricsParams, interval time.Duration) ([]lttb.Point, int, int, error) {
	q := queries[p.metric]
	points, rows, read, err := readStream(ctx, pool, p, interval, q.packed, decodePacked(q.scale))
	if noTable(err) || err == nil && rows == 0 {
		err = errNotPacked
	}
	return points, rows, read, err
}

var errNoData = errors.New("no data yet; run: go run ./cmd/generate")

var errNotPacked = errors.New("no packed data yet; run: go run ./cmd/generate -pack")

var errNotBuilt = errors.New("that table has not been built; run: go run ./cmd/generate -layouts")

func noTable(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42P01"
}

type dataset struct {
	IntervalSeconds int       `json:"interval_seconds"`
	Start           time.Time `json:"start"`
	End             time.Time `json:"end"` // excluded
	Seed            int64     `json:"seed"`
}

// loadDataset reads the row the generator writes when it has finished.
func loadDataset(ctx context.Context, pool *pgxpool.Pool) (d dataset, err error) {
	err = pool.QueryRow(ctx, "SELECT interval_seconds, start_at, end_at, seed FROM dataset").
		Scan(&d.IntervalSeconds, &d.Start, &d.End, &d.Seed)
	if errors.Is(err, pgx.ErrNoRows) || noTable(err) {
		return d, errNoData
	}
	d.Start, d.End = d.Start.UTC(), d.End.UTC()
	return d, err
}

type serverInfo struct {
	ID   int32  `json:"id"`
	Name string `json:"name"`
}

func loadServers(ctx context.Context, pool *pgxpool.Pool) ([]serverInfo, error) {
	rows, err := pool.Query(ctx, "SELECT id, name FROM servers ORDER BY id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[serverInfo])
}

// loadStorage returns the bytes on disk, with indexes, of the table behind each
// mode in the layout comparison. A table that has not been built is left out.
func loadStorage(ctx context.Context, pool *pgxpool.Pool) (map[string]int64, error) {
	// A partitioned table is the sum of its partitions. pg_partition_tree is
	// empty for a normal table.
	rows, err := pool.Query(ctx, `SELECT mode, coalesce(
			(SELECT sum(pg_total_relation_size(relid)) FROM pg_partition_tree(id)),
			pg_total_relation_size(id))::bigint
		FROM (VALUES ('raw_lttb', to_regclass('readings')),
		             ('by_day', to_regclass('readings_by_day')),
		             ('by_server', to_regclass('readings_by_server')),
		             ('lttb', to_regclass('readings_daily')),
		             ('packed', to_regclass('readings_packed'))) t (mode, id)
		WHERE id IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	storage := map[string]int64{}
	var mode string
	var bytes int64
	if _, err := pgx.ForEachRow(rows, []any{&mode, &bytes}, func() error {
		storage[mode] = bytes
		return nil
	}); err != nil {
		return nil, err
	}

	// A hypertable keeps its rows in other tables, so TimescaleDB has to add
	// them up. Its functions may be outside search_path.
	var extension string
	err = pool.QueryRow(ctx, `SELECT n.nspname FROM pg_extension e
		JOIN pg_namespace n ON n.oid = e.extnamespace
		WHERE e.extname = 'timescaledb' AND to_regclass('readings_timescale') IS NOT NULL`).Scan(&extension)
	if errors.Is(err, pgx.ErrNoRows) {
		return storage, nil
	}
	if err != nil {
		return nil, err
	}
	err = pool.QueryRow(ctx, "SELECT "+pgx.Identifier{extension}.Sanitize()+
		".hypertable_size(to_regclass('readings_timescale'))").Scan(&bytes)
	storage["timescale"] = bytes
	return storage, err
}

func serverExists(ctx context.Context, pool *pgxpool.Pool, id int32) (exists bool, err error) {
	err = pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM servers WHERE id = $1)", id).Scan(&exists)
	return exists, err
}
