package main

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Jonathan0823/fast-metrics-demo/internal/generator"
	"github.com/Jonathan0823/fast-metrics-demo/internal/store"
	"github.com/Jonathan0823/fast-metrics-demo/internal/testdb"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
)

func init() {
	gin.SetMode(gin.TestMode)
	gin.DefaultWriter = io.Discard
}

func get(router http.Handler, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func metricsPath(server, metric, from, to, mode string) string {
	return "/api/metrics?" + url.Values{
		"server": {server}, "metric": {metric}, "from": {from}, "to": {to}, "mode": {mode},
	}.Encode()
}

// Bad requests are rejected before the database is used, so no pool is needed.
func TestBadRequests(t *testing.T) {
	router := newRouter(nil)
	const from, to = "2026-11-24T00:00:00Z", "2026-11-25T00:00:00Z"
	for name, path := range map[string]string{
		"no parameters":  "/api/metrics",
		"server text":    metricsPath("one", "cpu", from, to, "raw"),
		"server zero":    metricsPath("0", "cpu", from, to, "raw"),
		"server too big": metricsPath("99999999999", "cpu", from, to, "raw"),
		"unknown metric": metricsPath("1", "disk", from, to, "raw"),
		"sql in metric":  metricsPath("1", "cpu FROM servers --", from, to, "raw"),
		"unknown mode":   metricsPath("1", "cpu", from, to, "fast"),
		"bad from":       metricsPath("1", "cpu", "yesterday", to, "raw"),
		"bad to":         metricsPath("1", "cpu", from, "2026-11-25", "raw"),
		"from equals to": metricsPath("1", "cpu", from, from, "raw"),
		"from after to":  metricsPath("1", "cpu", to, from, "raw"),
	} {
		rec := get(router, path)
		var body struct{ Error string }
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if rec.Code != http.StatusBadRequest || body.Error == "" {
			t.Errorf("%s: got %d %s", name, rec.Code, rec.Body)
		}
	}
}

// Runs every mode against a small dataset in a temporary schema.
func TestModes(t *testing.T) {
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

	// Nothing generated yet: the tables don't even exist.
	for _, path := range []string{"/api/info", metricsPath("1", "cpu", "2026-11-24T00:00:00Z", "2026-11-25T00:00:00Z", "raw")} {
		if rec := get(router, path); rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s without data: got %d %s", path, rec.Code, rec.Body)
		}
	}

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

	rec := get(router, "/api/info")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"start":"2026-11-28T00:00:00Z"`) ||
		!strings.Contains(rec.Body.String(), "server-02") {
		t.Fatalf("info: got %d %s", rec.Code, rec.Body)
	}

	if rec := get(router, metricsPath("3", "cpu", "2026-11-28T00:00:00Z", "2026-11-29T00:00:00Z", "raw")); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown server: got %d %s", rec.Code, rec.Body)
	}

	fetch := func(server, metric, from, to, mode string) (res metricsResponse) {
		t.Helper()
		rec := get(router, metricsPath(server, metric, from, to, mode))
		if rec.Code != http.StatusOK {
			t.Fatalf("got %d %s", rec.Code, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatal(err)
		}
		if res.Times == nil || res.Values == nil || len(res.Times) != len(res.Values) || res.Stats.PointsSent != len(res.Times) {
			t.Fatalf("bad response: %s", rec.Body)
		}
		return res
	}

	gaps := false
	for _, tc := range []struct{ name, from, to string }{
		{"full range", "2026-11-28T00:00:00Z", "2026-12-01T00:00:00Z"},
		{"partial days", "2026-11-28T13:20:00Z", "2026-11-30T07:45:00Z"},
		{"not aligned", "2026-11-28T13:20:17.5Z", "2026-11-30T07:45:00.000000001Z"},
		{"within one day", "2026-11-29T10:00:00Z", "2026-11-29T11:00:00Z"},
		{"other time zone", "2026-11-29T06:00:00+07:00", "2026-11-30T06:00:00+07:00"},
		{"beyond the data", "0001-01-01T00:00:00Z", "9999-12-31T00:00:00Z"},
		{"outside the data", "2027-01-01T00:00:00Z", "2027-02-01T00:00:00Z"},
		{"between readings", "2026-11-29T10:00:01Z", "2026-11-29T10:00:59Z"},
	} {
		for _, server := range []string{"1", "2"} {
			for _, metric := range []string{"cpu", "memory", "response_ms"} {
				raw := fetch(server, metric, tc.from, tc.to, "raw")
				daily := fetch(server, metric, tc.from, tc.to, "daily")
				if !slices.Equal(raw.Times, daily.Times) || !slices.Equal(raw.Values, daily.Values) {
					t.Fatalf("%s, server %s, %s: raw has %d points, daily %d, or they differ",
						tc.name, server, metric, len(raw.Times), len(daily.Times))
				}

				small := fetch(server, metric, tc.from, tc.to, "lttb")
				if len(small.Times) != min(len(raw.Times), lttbPoints) {
					t.Fatalf("%s: lttb sent %d of %d points", tc.name, len(small.Times), len(raw.Times))
				}
				for i, at := range small.Times {
					j, found := slices.BinarySearch(raw.Times, at)
					if !found || raw.Values[j] != small.Values[i] || i > 0 && at <= small.Times[i-1] {
						t.Fatalf("%s: lttb is not an ordered subset of raw", tc.name)
					}
				}
				// stream and packed read the same readings as daily and send some
				// of them, or all of them for a short range. packed values are
				// rounded, so they are only within half a step.
				half := 0.005
				if metric == "response_ms" {
					half = 0.05
				}
				for _, mode := range []struct {
					name      string
					tolerance float64
				}{{"stream", 0}, {"packed", half + 1e-4}} {
					res := fetch(server, metric, tc.from, tc.to, mode.name)
					if res.Stats.PointsRead != daily.Stats.PointsRead || res.Stats.RowsRead != daily.Stats.RowsRead {
						t.Fatalf("%s: %s read %+v, daily %+v", tc.name, mode.name, res.Stats, daily.Stats)
					}
					n := len(res.Times)
					if n > lttbPoints || n > len(daily.Times) || len(daily.Times) > 0 && (n == 0 ||
						res.Times[0] != daily.Times[0] || res.Times[n-1] != daily.Times[len(daily.Times)-1]) {
						t.Fatalf("%s: %s sent %d of %d points, or lost an end", tc.name, mode.name, n, len(daily.Times))
					}
					if len(daily.Times) <= lttbPoints && n != len(daily.Times) {
						t.Fatalf("%s: %s sent %d of only %d points", tc.name, mode.name, n, len(daily.Times))
					}
					for i, at := range res.Times {
						j, found := slices.BinarySearch(daily.Times, at)
						if !found || math.Abs(float64(daily.Values[j])-float64(res.Values[i])) > mode.tolerance ||
							i > 0 && at <= res.Times[i-1] {
							t.Fatalf("%s: %s is not an ordered subset of daily", tc.name, mode.name)
						}
					}
				}
				if tc.name == "partial days" && len(daily.Times) <= lttbPoints {
					t.Fatalf("only %d points, so partial days were not downsampled", len(daily.Times))
				}
				if tc.name == "full range" {
					gaps = gaps || len(raw.Times) < cfg.Slots()
					if len(raw.Times) <= lttbPoints {
						t.Fatalf("only %d points, so lttb was not tested", len(raw.Times))
					}
				}
			}
		}
	}
	if !gaps {
		t.Fatal("test data has no gaps")
	}

	// Without packed rows, or without the table, packed mode says what to run.
	for _, statement := range []string{"TRUNCATE readings_packed", "DROP TABLE readings_packed"} {
		if _, err := conn.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
		rec := get(router, metricsPath("1", "cpu", "2026-11-28T00:00:00Z", "2026-11-29T00:00:00Z", "packed"))
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "go run ./cmd/generate -pack") {
			t.Fatalf("after %s: got %d %s", statement, rec.Code, rec.Body)
		}
	}
}
