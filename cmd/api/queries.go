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
var queries = map[string]struct{ raw, daily string }{
	"cpu": {
		raw:   "SELECT recorded_at, cpu FROM readings WHERE server_id = $1 AND recorded_at >= $2 AND recorded_at < $3 ORDER BY recorded_at",
		daily: "SELECT day, cpu FROM readings_daily WHERE server_id = $1 AND day >= $2 AND day <= $3 ORDER BY day",
	},
	"memory": {
		raw:   "SELECT recorded_at, memory FROM readings WHERE server_id = $1 AND recorded_at >= $2 AND recorded_at < $3 ORDER BY recorded_at",
		daily: "SELECT day, memory FROM readings_daily WHERE server_id = $1 AND day >= $2 AND day <= $3 ORDER BY day",
	},
	"response_ms": {
		raw:   "SELECT recorded_at, response_ms FROM readings WHERE server_id = $1 AND recorded_at >= $2 AND recorded_at < $3 ORDER BY recorded_at",
		daily: "SELECT day, response_ms FROM readings_daily WHERE server_id = $1 AND day >= $2 AND day <= $3 ORDER BY day",
	},
}

// readRaw reads one row per reading. It also returns the number of rows.
func readRaw(ctx context.Context, pool *pgxpool.Pool, p metricsParams, interval time.Duration) ([]lttb.Point, int, error) {
	rows, err := pool.Query(ctx, queries[p.metric].raw, p.server, p.from, p.to)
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

// readDaily reads one row per day and works out each reading's time from its
// position in the array. It returns the same points as readRaw.
func readDaily(ctx context.Context, pool *pgxpool.Pool, p metricsParams, interval time.Duration) ([]lttb.Point, int, error) {
	const day = 24 * time.Hour
	firstDay := p.from.Truncate(day)
	lastDay := p.to.Add(-time.Microsecond).Truncate(day) // to is excluded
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

		// slot(t) is the first array position at or after t. It trims the first
		// and last day to the range.
		slot := func(t time.Time) int {
			offset := max(t.Sub(date), 0)
			return min(int((offset+interval-1)/interval), len(values))
		}
		for i := slot(p.from); i < slot(p.to); i++ {
			if values[i].Valid {
				at := date.Add(time.Duration(i) * interval)
				points = append(points, lttb.Point{Time: at.Unix(), Value: values[i].Float32})
			}
		}
	}
	return points, count, rows.Err()
}

var errNoData = errors.New("no data yet; run: go run ./cmd/generate")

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
	var pgErr *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || errors.As(err, &pgErr) && pgErr.Code == "42P01" { // no such table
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

func serverExists(ctx context.Context, pool *pgxpool.Pool, id int32) (exists bool, err error) {
	err = pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM servers WHERE id = $1)", id).Scan(&exists)
	return exists, err
}
