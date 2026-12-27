package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Jonathan0823/fast-metrics-demo/internal/generator"
	"github.com/Jonathan0823/fast-metrics-demo/internal/store"
	"github.com/Jonathan0823/fast-metrics-demo/internal/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The layout modes return the same points as lttb, on a small dataset.
func TestLayoutModes(t *testing.T) {
	ctx := context.Background()
	conn, schema := testdb.New(t)
	config, err := pgxpool.ParseConfig(store.URL())
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close) // runs before the schema is dropped
	router := newRouter(pool)

	cfg := generator.Config{
		Start:    time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC),
		Days:     3,
		Interval: time.Minute,
		Servers:  2,
		Seed:     1,
	}
	if err := store.Run(ctx, conn, cfg, false, io.Discard); err != nil {
		t.Fatal(err)
	}

	const from, to = "2026-11-28T13:20:00Z", "2026-11-30T07:45:00Z"
	for _, mode := range []string{"by_day", "by_server", "timescale"} {
		rec := get(router, metricsPath("1", "cpu", from, to, mode))
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "go run ./cmd/generate -layouts") {
			t.Fatalf("%s before the build: got %d %s", mode, rec.Code, rec.Body)
		}
	}
	if err := store.Layouts(ctx, conn, io.Discard); err != nil {
		t.Fatal(err)
	}

	var info struct{ Storage map[string]int64 }
	if err := json.Unmarshal(get(router, "/api/info").Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"raw_lttb", "by_day", "by_server", "lttb", "packed"} {
		if info.Storage[mode] <= 0 {
			t.Errorf("no storage for %s: %v", mode, info.Storage)
		}
	}

	fetch := func(t *testing.T, server, metric, mode string) (res metricsResponse) {
		t.Helper()
		rec := get(router, metricsPath(server, metric, from, to, mode))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: got %d %s", mode, rec.Code, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		return res
	}
	for _, mode := range []string{"raw_lttb", "by_day", "by_server", "timescale"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "timescale" {
				skipWithoutTimescale(t, pool)
			}
			for _, server := range []string{"1", "2"} {
				for _, metric := range []string{"cpu", "memory", "response_ms"} {
					want, got := fetch(t, server, metric, "lttb"), fetch(t, server, metric, mode)
					if len(want.Times) != lttbPoints || !slices.Equal(want.Times, got.Times) || !slices.Equal(want.Values, got.Values) {
						t.Fatalf("server %s, %s: %d points, lttb %d, or they differ", server, metric, len(got.Times), len(want.Times))
					}
					if got.Stats.PointsRead != want.Stats.PointsRead || got.Stats.RowsRead != got.Stats.PointsRead {
						t.Fatalf("server %s, %s: read %+v, lttb %+v", server, metric, got.Stats, want.Stats)
					}
				}
			}
		})
	}
}

func skipWithoutTimescale(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	var installed bool
	err := pool.QueryRow(context.Background(), "SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'timescaledb')").
		Scan(&installed)
	if err != nil {
		t.Fatal(err)
	}
	if !installed {
		t.Skip("the timescaledb extension is not installed")
	}
}
