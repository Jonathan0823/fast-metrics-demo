package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParseStat(t *testing.T) {
	// The name holds spaces and brackets. utime is 250 ticks and stime 50.
	got, err := parseStat("42 (a) b (c) S 1 42 42 0 -1 4194560 900 0 0 0 250 50 7 8 20 0 9 0 100\n")
	if err != nil || got != 3*time.Second {
		t.Errorf("got %v, %v", got, err)
	}
	for _, bad := range []string{"", "42 (api) S 1 2", "42 (api) S 1 42 42 0 -1 0 0 0 0 0 x 50"} {
		if _, err := parseStat(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestParseValue(t *testing.T) {
	status := "Name:\tapi\nVmHWM:\t   20480 kB\nVmRSS:\t   10240 kB\n"
	if got, err := parseValue(status, "VmRSS:"); err != nil || got != 10240 {
		t.Errorf("status: got %d, %v", got, err)
	}
	cpu := "usage_usec 123456\nuser_usec 100000\n"
	if got, err := parseValue(cpu, "usage_usec"); err != nil || got != 123456 {
		t.Errorf("cpu.stat: got %d, %v", got, err)
	}
	if _, err := parseValue(cpu, "VmHWM:"); err == nil {
		t.Error("a missing name was accepted")
	}
}

func TestFlags(t *testing.T) {
	cfg, err := parseFlags(nil, io.Discard)
	if err != nil || cfg.requests != 100 || cfg.container != "" || cfg.containerCLI != "podman" ||
		!slices.Equal(cfg.users, []int{1, 10}) || !slices.Equal(cfg.days, []int{30}) ||
		!slices.Equal(cfg.modes, []string{"raw", "daily", "lttb", "stream", "packed"}) {
		t.Fatalf("defaults: %+v, %v", cfg, err)
	}
	for _, args := range [][]string{{"-users", "0"}, {"-days", "1,1"}, {"-days", ""}, {"-requests", "0"}, {"-modes", "raw,raw"}, {"-modes", "nope"}, {"extra"}} {
		if _, err := parseFlags(args, io.Discard); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}

func TestTable(t *testing.T) {
	results := []result{{mode: "stream", users: 10, idleKB: 12500, peakKB: 25000,
		apiCPU: 1.25, databaseCPU: 3, median: 20, p95: 30.04, perSecond: 99.96}}
	want := "\n## Last 30 days\n\n" +
		"| Mode | Users | Idle RSS | Peak RSS | API CPU per request | PostgreSQL CPU per request | Latency (median) | Latency (95th percentile) | Requests/s |\n" +
		"|---|---:|---:|---:|---:|---:|---:|---:|---:|\n" +
		"| stream | 10 | 12.8 MB | 25.6 MB | 1.2 ms | 3.0 ms | 20.0 ms | 30.0 ms | 100.0 |\n"
	if got := table(30, results, true); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := table(1, results, false); strings.Contains(got, "PostgreSQL") || !strings.Contains(got, "## Last 1 day\n") {
		t.Errorf("without the database column:\n%s", got)
	}
}

func TestLoad(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/broken" {
			http.Error(w, "broken", http.StatusInternalServerError)
		}
	}))
	defer server.Close()
	got, err := load(context.Background(), server.Client(), []string{server.URL}, 20, 4)
	if err != nil || len(got) != 20 || slices.Contains(got, 0) {
		t.Errorf("got %v, %v", got, err)
	}
	_, err = load(context.Background(), server.Client(), []string{server.URL + "/broken"}, 20, 4)
	if err == nil || !strings.Contains(err.Error(), "status 500") {
		t.Errorf("failing API: got %v", err)
	}
}
