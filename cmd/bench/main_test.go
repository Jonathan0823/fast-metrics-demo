package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestPercentile(t *testing.T) {
	values := []float64{5, 1, 4, 2, 3}
	for p, want := range map[int]float64{0: 1, 50: 3, 95: 5, 100: 5} {
		if got := percentile(values, p); got != want {
			t.Errorf("percentile %d: got %g, want %g", p, got, want)
		}
	}
	if !slices.Equal(values, []float64{5, 1, 4, 2, 3}) {
		t.Errorf("values were reordered: %v", values)
	}
	if got := median([]float64{4, 1, 3, 2}); got != 2 {
		t.Errorf("median of an even count: got %g, want 2", got)
	}
	twenty := make([]float64, 20)
	for i := range twenty {
		twenty[i] = float64(i + 1)
	}
	if got := percentile(twenty, 95); got != 19 {
		t.Errorf("95th of 1..20: got %g, want 19", got)
	}
}

func TestRotateAndSpread(t *testing.T) {
	modes := strings.Split(defaultModes, ",")
	for round, want := range []string{
		"raw daily lttb stream packed", "daily lttb stream packed raw", "lttb stream packed raw daily",
		"stream packed raw daily lttb", "packed raw daily lttb stream", "raw daily lttb stream packed",
	} {
		if got := strings.Join(rotate(modes, round), " "); got != want {
			t.Errorf("round %d: got %s, want %s", round, got, want)
		}
	}
	if got := spread(50, 5); !slices.Equal(got, []int{0, 10, 20, 30, 40}) {
		t.Errorf("spread(50, 5) = %v", got)
	}
	if got := spread(3, 3); !slices.Equal(got, []int{0, 1, 2}) {
		t.Errorf("spread(3, 3) = %v", got)
	}
}

func TestFormatting(t *testing.T) {
	for got, want := range map[string]string{
		formatCount(7):          "7",
		formatCount(1000):       "1,000",
		formatCount(1234567):    "1,234,567",
		formatBytes(999):        "999 B",
		formatBytes(12340):      "12.3 kB",
		formatBytes(2500000):    "2.50 MB",
		versus("raw", 100, 25):  "4.0× faster than raw",
		versus("raw", 100, 5):   "20× faster than raw",
		versus("raw", 100, 200): "2.0× slower than raw",
		versus("raw", 100, 101): "about the same as raw",
		versus("lttb", 100, 50): "2.0× faster than lttb",
		label("by_day"):         "Partitioned by day + LTTB",
		label("lttb"):           "lttb",
		dayCount(1):             "1 day",
		dayCount(30):            "30 days",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestFlags(t *testing.T) {
	cfg, err := parseFlags(nil, io.Discard)
	if err != nil || cfg.runs != 20 || cfg.warmup != 3 || cfg.servers != 5 || cfg.metric != "cpu" ||
		cfg.url != "http://127.0.0.1:8080" || !slices.Equal(cfg.days, []int{1, 7, 30}) {
		t.Fatalf("defaults: %+v, %v", cfg, err)
	}
	for _, args := range [][]string{
		{"-url", "127.0.0.1:8080"}, {"-runs", "0"}, {"-warmup", "-1"}, {"-servers", "0"},
		{"-days", ""}, {"-days", "0"}, {"-days", "1,1"}, {"-days", "week"}, {"-metric", "disk"}, {"extra"},
		{"-modes", ""}, {"-modes", "raw,raw"}, {"-modes", "raw,fast"},
	} {
		if _, err := parseFlags(args, io.Discard); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}

// fakeAPI has 4 servers and 30 days. It notes each metrics request.
type fakeAPI struct {
	requests     []string // "server mode"
	status       int      // status of lttb replies, if set
	dailyDiffers bool
	byDayDiffers bool
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/info" {
		fmt.Fprint(w, `{"dataset":{"interval_seconds":5,"start":"2026-11-01T00:00:00Z","end":"2026-12-01T00:00:00Z"},
			"servers":[{"id":1},{"id":2},{"id":3},{"id":4}]}`)
		return
	}
	query := r.URL.Query()
	mode := query.Get("mode")
	f.requests = append(f.requests, query.Get("server")+" "+mode)
	if query.Get("to") != "2026-12-01T00:00:00Z" || r.Header.Get("Accept-Encoding") != "identity" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if mode == "lttb" && f.status != 0 {
		http.Error(w, "broken", f.status)
		return
	}
	value := 1.5
	if mode == "daily" && f.dailyDiffers || mode == "by_day" && f.byDayDiffers {
		value = 2
	}
	fmt.Fprintf(w, `{"times":[1],"values":[%g],"stats":{"query_ms":2.5,"rows_read":17280,"points_sent":1000}}`, value)
}

// bench runs the command against a fake API and returns stdout.
func bench(t *testing.T, ctx context.Context, api *fakeAPI, args ...string) (string, error) {
	t.Helper()
	server := httptest.NewServer(api)
	defer server.Close()
	var stdout strings.Builder
	err := run(ctx, append([]string{"-url", server.URL}, args...), &stdout, io.Discard)
	return stdout.String(), err
}

func TestRun(t *testing.T) {
	api := &fakeAPI{}
	out, err := bench(t, context.Background(), api, "-runs", "2", "-warmup", "1", "-servers", "2", "-days", "1,30")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"servers [1 3]", "4 servers, 30 days", "## Last 1 day\n", "## Last 30 days\n",
		"| raw | 17,280 | 1,000 |", "| lttb |", "| stream |", "| packed |", "| 2.5 ms |"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	// Per server and range: the check, one warm-up round, then rotating rounds.
	want := []string{"raw", "daily", "raw", "daily", "lttb", "stream", "packed",
		"raw", "daily", "lttb", "stream", "packed", "daily", "lttb", "stream", "packed", "raw"}
	if len(api.requests) != 2*2*len(want) {
		t.Fatalf("got %d requests", len(api.requests))
	}
	for i, mode := range want {
		if api.requests[i] != "1 "+mode {
			t.Errorf("request %d: got %q, want mode %s", i, api.requests[i], mode)
		}
	}
}

func TestRunModes(t *testing.T) {
	api := &fakeAPI{}
	out, err := bench(t, context.Background(), api, "-runs", "1", "-warmup", "0", "-servers", "1", "-days", "1",
		"-modes", "by_day, by_server,timescale,raw_lttb")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"| vs Partitioned by day + LTTB |", "| Partitioned by day + LTTB |",
		"| Partitioned by server + LTTB |", "| TimescaleDB + LTTB |", "| Raw rows + LTTB |"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	// The two checks, then one round.
	want := "1 raw,1 daily,1 by_day,1 by_server,1 timescale,1 raw_lttb,1 by_day,1 by_server,1 timescale,1 raw_lttb"
	if got := strings.Join(api.requests, ","); got != want {
		t.Errorf("requests: got %s, want %s", got, want)
	}
}

func TestRunFails(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, tc := range map[string]struct {
		ctx  context.Context
		api  fakeAPI
		args []string
		want string
	}{
		"failing status":   {api: fakeAPI{status: 500}, want: "status 500"},
		"redirect":         {api: fakeAPI{status: 302}, want: "status 302"},
		"mismatch":         {api: fakeAPI{dailyDiffers: true}, want: "raw and daily differ"},
		"layout mismatch":  {api: fakeAPI{byDayDiffers: true}, args: []string{"-modes", "lttb,by_day"}, want: "lttb and by_day differ"},
		"range too long":   {args: []string{"-days", "1,31"}, want: "longer than the dataset"},
		"too many servers": {args: []string{"-servers", "5"}, want: "only 4"},
		"cancelled":        {ctx: cancelled, want: "context canceled"},
	} {
		if tc.ctx == nil {
			tc.ctx = context.Background()
		}
		out, err := bench(t, tc.ctx, &tc.api, append([]string{"-servers", "1", "-days", "1"}, tc.args...)...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got error %v, want %q", name, err, tc.want)
		}
		if out != "" {
			t.Errorf("%s: printed %q", name, out)
		}
	}
}
