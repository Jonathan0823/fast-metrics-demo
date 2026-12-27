package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/Jonathan0823/fast-metrics-demo/internal/lttb"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
)

// lttbPoints is the most points a downsampling mode sends.
const lttbPoints = 1000

var modes = []string{"raw", "daily", "lttb", "stream", "packed", "raw_lttb", "by_day", "by_server", "timescale"}

// downsampled are the modes that read the whole range and then run LTTB.
var downsampled = []string{"lttb", "raw_lttb", "by_day", "by_server", "timescale"}

func newRouter(pool *pgxpool.Pool) *gin.Engine {
	router := gin.New()
	router.Use(gin.Logger(), gin.Recovery())
	api := &api{pool}
	router.GET("/api/info", api.info)
	router.GET("/api/metrics", api.metrics)
	addPage(router)
	return router
}

type api struct {
	pool *pgxpool.Pool
}

type stats struct {
	QueryMS    float64 `json:"query_ms"`   // query, receive and decode; also LTTB in stream and packed modes
	ProcessMS  float64 `json:"process_ms"` // LTTB
	RowsRead   int     `json:"rows_read"`
	PointsRead int     `json:"points_read"` // readings in the range
	PointsSent int     `json:"points_sent"`
}

type metricsResponse struct {
	Mode   string    `json:"mode"`
	Times  []int64   `json:"times"`  // unix seconds
	Values []float32 `json:"values"` // float32 encodes as short decimals, like 41.23
	Stats  stats     `json:"stats"`
}

type metricsParams struct {
	server       int32
	metric, mode string
	from, to     time.Time
}

// parseParams checks the query string. get returns one parameter.
func parseParams(get func(string) string) (p metricsParams, err error) {
	server, err := strconv.ParseInt(get("server"), 10, 32)
	if err != nil || server < 1 {
		return p, errors.New("server must be a positive whole number")
	}
	p.server = int32(server)

	p.metric = get("metric")
	if _, ok := queries[p.metric]; !ok {
		return p, errors.New("metric must be cpu, memory or response_ms")
	}
	p.mode = get("mode")
	if !slices.Contains(modes, p.mode) {
		return p, errors.New("mode must be raw, daily, lttb, stream, packed, raw_lttb, by_day, by_server or timescale")
	}

	for _, field := range []struct {
		name string
		to   *time.Time
	}{{"from", &p.from}, {"to", &p.to}} {
		t, err := time.Parse(time.RFC3339, get(field.name))
		if err != nil {
			return p, fmt.Errorf("%s must be an RFC 3339 time like 2026-11-24T00:00:00Z", field.name)
		}
		*field.to = t.UTC()
	}
	if !p.from.Before(p.to) {
		return p, errors.New("from must be before to")
	}
	return p, nil
}

func (a *api) info(c *gin.Context) {
	ctx := c.Request.Context()
	data, err := loadDataset(ctx, a.pool)
	if err != nil {
		fail(c, err)
		return
	}
	servers, err := loadServers(ctx, a.pool)
	if err != nil {
		fail(c, err)
		return
	}
	storage, err := loadStorage(ctx, a.pool)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"dataset": data, "servers": servers, "storage": storage})
}

func (a *api) metrics(c *gin.Context) {
	// Every load must reach the server, or the page would time a cached reply.
	c.Header("Cache-Control", "no-store")
	p, err := parseParams(c.Query)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	response, err := a.read(c.Request.Context(), p)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, response)
}

var errUnknownServer = errors.New("unknown server")

func (a *api) read(ctx context.Context, p metricsParams) (metricsResponse, error) {
	var res metricsResponse
	data, err := loadDataset(ctx, a.pool)
	if err != nil {
		return res, err
	}
	exists, err := serverExists(ctx, a.pool, p.server)
	if err != nil {
		return res, err
	}
	if !exists {
		return res, errUnknownServer
	}

	// Clamp to the data, so a huge range costs no more than the whole dataset.
	if p.from.Before(data.Start) {
		p.from = data.Start
	}
	if p.to.After(data.End) {
		p.to = data.End
	}

	points := []lttb.Point{}
	rows, read := 0, 0
	start := time.Now()
	if p.from.Before(p.to) { // false if the range is outside the data
		// PostgreSQL keeps microseconds. Rounding up selects the same readings.
		p.from, p.to = ceilMicro(p.from), ceilMicro(p.to)
		interval := time.Duration(data.IntervalSeconds) * time.Second
		switch p.mode {
		case "raw", "raw_lttb":
			points, rows, err = readRaw(ctx, a.pool, queries[p.metric].raw, p, interval)
			read = len(points)
		case "by_day":
			points, rows, err = readLayout(ctx, a.pool, queries[p.metric].byDay, p, interval)
			read = len(points)
		case "by_server":
			points, rows, err = readLayout(ctx, a.pool, queries[p.metric].byServer, p, interval)
			read = len(points)
		case "timescale":
			points, rows, err = readLayout(ctx, a.pool, queries[p.metric].timescale, p, interval)
			read = len(points)
		// In stream and packed modes, reading and LTTB are interleaved, so
		// query_ms covers both and process_ms stays 0.
		case "stream":
			points, rows, read, err = readStream(ctx, a.pool, p, interval, queries[p.metric].daily, decodeReals)
		case "packed":
			points, rows, read, err = readPacked(ctx, a.pool, p, interval)
		default:
			points, rows, err = readDaily(ctx, a.pool, p, interval)
			read = len(points)
		}
		if err != nil {
			return res, err
		}
	}
	res.Mode = p.mode
	res.Stats = stats{QueryMS: millis(time.Since(start)), RowsRead: rows, PointsRead: read}

	if slices.Contains(downsampled, p.mode) {
		start = time.Now()
		points = lttb.Downsample(points, lttbPoints)
		res.Stats.ProcessMS = millis(time.Since(start))
	}

	res.Times = make([]int64, len(points))
	res.Values = make([]float32, len(points))
	for i, point := range points {
		res.Times[i], res.Values[i] = point.Time, point.Value
	}
	res.Stats.PointsSent = len(points)
	return res, nil
}

// fail sends the matching error. Database errors are logged, not sent.
func fail(c *gin.Context, err error) {
	switch {
	case errors.Is(err, errUnknownServer):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, errNoData), errors.Is(err, errNotPacked), errors.Is(err, errNotBuilt):
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
	default:
		log.Printf("%s: %v", c.Request.URL.Path, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal error"})
	}
}

func ceilMicro(t time.Time) time.Time {
	return t.Add(time.Microsecond - 1).Truncate(time.Microsecond)
}

func millis(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
