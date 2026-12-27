// Command bench calls the running API over HTTP, the way the page does, and
// prints a Markdown table of the timings for each range.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// defaultModes are measured in this order; raw first, as the others are compared
// to it.
const defaultModes = "raw,daily,lttb,stream,packed"

// knownModes are all the modes of the API.
var knownModes = []string{"raw", "daily", "lttb", "stream", "packed", "raw_lttb", "by_day", "by_server", "timescale"}

// samePoints are the modes that must return identical points.
var samePoints = []string{"lttb", "raw_lttb", "by_day", "by_server", "timescale"}

const day = 24 * time.Hour

type config struct {
	url, metric           string
	runs, warmup, servers int
	days                  []int
	modes                 []string
}

func main() {
	// ctx is cancelled by Ctrl+C.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		if ctx.Err() != nil {
			err = errors.New("interrupted, no results")
		}
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// parseFlags reads and checks the command line.
func parseFlags(args []string, stderr io.Writer) (config, error) {
	var c config
	var days, modes string
	flags := flag.NewFlagSet("bench", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&c.url, "url", "http://127.0.0.1:8080", "address of the running API")
	flags.IntVar(&c.runs, "runs", 20, "measured runs per server, mode and range")
	flags.IntVar(&c.warmup, "warmup", 3, "unmeasured runs before them")
	flags.IntVar(&c.servers, "servers", 5, "number of servers, spread evenly over the available ones")
	flags.StringVar(&days, "days", "1,7,30", "ranges in days, comma separated")
	flags.StringVar(&c.metric, "metric", "cpu", "cpu, memory or response_ms")
	flags.StringVar(&modes, "modes", defaultModes, "modes to measure, comma separated: "+strings.Join(knownModes, ", "))
	if err := flags.Parse(args); err != nil {
		return c, err
	}

	c.url = strings.TrimSuffix(c.url, "/")
	address, err := url.Parse(c.url)
	switch {
	case flags.NArg() > 0:
		return c, fmt.Errorf("unexpected argument %q", flags.Arg(0))
	case err != nil || address.Scheme != "http" && address.Scheme != "https" || address.Host == "":
		return c, errors.New("-url must look like http://127.0.0.1:8080")
	case c.runs < 1:
		return c, errors.New("-runs must be at least 1")
	case c.warmup < 0:
		return c, errors.New("-warmup must not be negative")
	case c.servers < 1:
		return c, errors.New("-servers must be at least 1")
	case c.metric != "cpu" && c.metric != "memory" && c.metric != "response_ms":
		return c, errors.New("-metric must be cpu, memory or response_ms")
	}
	for _, text := range strings.Split(days, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(text))
		if err != nil || n < 1 || slices.Contains(c.days, n) {
			return c, errors.New("-days must be different positive whole numbers, like 1,7,30")
		}
		c.days = append(c.days, n)
	}
	for _, mode := range strings.Split(modes, ",") {
		mode = strings.TrimSpace(mode)
		if !slices.Contains(knownModes, mode) || slices.Contains(c.modes, mode) {
			return c, fmt.Errorf("-modes must be different names out of %s", strings.Join(knownModes, ", "))
		}
		c.modes = append(c.modes, mode)
	}
	return c, nil
}

// info is the reply of /api/info.
type info struct {
	Dataset struct {
		IntervalSeconds int       `json:"interval_seconds"`
		Start           time.Time `json:"start"`
		End             time.Time `json:"end"` // excluded
	} `json:"dataset"`
	Servers []struct {
		ID int32 `json:"id"`
	} `json:"servers"`
}

// reply holds the parts of an /api/metrics reply that are needed.
type reply struct {
	Times  []int64   `json:"times"`
	Values []float32 `json:"values"`
	Stats  struct {
		QueryMS    float64 `json:"query_ms"`
		RowsRead   int     `json:"rows_read"`
		PointsSent int     `json:"points_sent"`
	} `json:"stats"`
}

// sample is one measured request.
type sample struct {
	rows, points, bytes int
	databaseMS, totalMS float64
}

// client sends one request at a time, so it keeps reusing one connection.
type client struct {
	http *http.Client
	base string
}

func newClient(base string) client {
	return client{base: base, http: &http.Client{
		Transport: &http.Transport{DisableCompression: true},
		// A redirect is returned as it is, and fails as a non-200 reply.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// get fetches one path. The time runs from just before the request is sent
// until the whole body has been read.
func (c client) get(ctx context.Context, path string) (body []byte, took time.Duration, err error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, 0, err
	}
	request.Header.Set("Accept-Encoding", "identity") // no compression

	start := time.Now() // Since uses the monotonic clock
	response, err := c.http.Do(request)
	if err != nil {
		return nil, 0, err
	}
	defer response.Body.Close()
	body, err = io.ReadAll(response.Body)
	took = time.Since(start)

	if err != nil {
		return nil, 0, fmt.Errorf("GET %s: %w", path, err)
	}
	if response.StatusCode != http.StatusOK {
		return nil, 0, fmt.Errorf("GET %s: status %d: %.200s", path, response.StatusCode, body)
	}
	return body, took, nil
}

// getJSON fetches one path and decodes it, after the timed part.
func (c client) getJSON(ctx context.Context, path string, to any) (bytes int, took time.Duration, err error) {
	body, took, err := c.get(ctx, path)
	if err != nil {
		return 0, 0, err
	}
	if err := json.Unmarshal(body, to); err != nil {
		return 0, 0, fmt.Errorf("GET %s: %w", path, err)
	}
	return len(body), took, nil
}

func metricsPath(server int32, metric string, from, to time.Time, mode string) string {
	return "/api/metrics?" + url.Values{
		"server": {strconv.Itoa(int(server))},
		"metric": {metric},
		"from":   {from.UTC().Format(time.RFC3339Nano)},
		"to":     {to.UTC().Format(time.RFC3339Nano)},
		"mode":   {mode},
	}.Encode()
}

// verify checks that raw and daily return the same times and values.
func (c client) verify(ctx context.Context, path func(mode string) string) error {
	var raw, daily reply
	if _, _, err := c.getJSON(ctx, path("raw"), &raw); err != nil {
		return err
	}
	if _, _, err := c.getJSON(ctx, path("daily"), &daily); err != nil {
		return err
	}
	if len(raw.Times) == 0 {
		return fmt.Errorf("GET %s: no readings", path("raw"))
	}
	if !slices.Equal(raw.Times, daily.Times) || !slices.Equal(raw.Values, daily.Values) {
		return fmt.Errorf("raw and daily differ (%d and %d points): GET %s", len(raw.Times), len(daily.Times), path("raw"))
	}
	return nil
}

// verifySame checks that the selected modes of samePoints agree.
func (c client) verifySame(ctx context.Context, path func(mode string) string, modes []string) error {
	var same []string
	for _, mode := range modes {
		if slices.Contains(samePoints, mode) {
			same = append(same, mode)
		}
	}
	if len(same) < 2 {
		return nil
	}
	var first reply
	for i, mode := range same {
		var r reply
		if _, _, err := c.getJSON(ctx, path(mode), &r); err != nil {
			return err
		}
		if i == 0 {
			first = r
		} else if !slices.Equal(first.Times, r.Times) || !slices.Equal(first.Values, r.Values) {
			return fmt.Errorf("%s and %s differ (%d and %d points): GET %s",
				same[0], mode, len(first.Times), len(r.Times), path(mode))
		}
	}
	return nil
}

// measure runs the warm-ups and the measured rounds for one server and range,
// and adds the measured requests to samples.
func (c client) measure(ctx context.Context, cfg config, path func(mode string) string, samples map[string][]sample) error {
	if err := c.verify(ctx, path); err != nil {
		return err
	}
	if err := c.verifySame(ctx, path, cfg.modes); err != nil {
		return err
	}
	for range cfg.warmup {
		for _, mode := range cfg.modes {
			if _, _, err := c.get(ctx, path(mode)); err != nil {
				return err
			}
		}
	}
	for round := range cfg.runs {
		for _, mode := range rotate(cfg.modes, round) {
			var r reply
			bytes, took, err := c.getJSON(ctx, path(mode), &r)
			if err != nil {
				return err
			}
			samples[mode] = append(samples[mode], sample{
				rows: r.Stats.RowsRead, points: r.Stats.PointsSent, bytes: bytes,
				databaseMS: r.Stats.QueryMS, totalMS: float64(took) / float64(time.Millisecond),
			})
		}
	}
	return nil
}

// run measures everything, then writes the whole report at once, so a failure
// or Ctrl+C leaves no partial table.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	cfg, err := parseFlags(args, stderr)
	if err != nil {
		return err
	}
	c := newClient(cfg.url)

	var data info
	if _, _, err := c.getJSON(ctx, "/api/info", &data); err != nil {
		return err
	}
	start, end := data.Dataset.Start, data.Dataset.End
	available := len(data.Servers)
	if cfg.servers > available {
		return fmt.Errorf("-servers is %d, but there are only %d", cfg.servers, available)
	}
	length := end.Sub(start).Hours() / 24
	for _, days := range cfg.days {
		if float64(days) > length {
			return fmt.Errorf("a range of %d days is longer than the dataset (%g days)", days, length)
		}
	}
	servers := make([]int32, cfg.servers)
	for i, index := range spread(available, cfg.servers) {
		servers[i] = data.Servers[index].ID
	}

	var report strings.Builder
	fmt.Fprintf(&report, "Settings: metric %s, %d measured runs per server, mode and range, warm-up runs per mode: %d, servers %v.\n\n",
		cfg.metric, cfg.runs, cfg.warmup, servers)
	fmt.Fprintf(&report, "Dataset: %d servers, %g days (%s to %s), one reading every %d s.\n\n",
		available, length, start.UTC().Format(time.RFC3339), end.UTC().Format(time.RFC3339), data.Dataset.IntervalSeconds)
	fmt.Fprintf(&report, "Benchmark client: %s, %s/%s, %d CPUs.\n",
		runtime.Version(), runtime.GOOS, runtime.GOARCH, runtime.NumCPU())

	for _, days := range cfg.days {
		from := end.Add(-time.Duration(days) * day)
		samples := map[string][]sample{} // pooled over the servers
		for i, server := range servers {
			fmt.Fprintf(stderr, "%s, server %d (%d of %d)\n", dayCount(days), server, i+1, len(servers))
			path := func(mode string) string { return metricsPath(server, cfg.metric, from, end, mode) }
			if err := c.measure(ctx, cfg, path, samples); err != nil {
				return err
			}
		}
		report.WriteString(table(days, cfg.modes, samples))
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	_, err = io.WriteString(stdout, report.String())
	return err
}
