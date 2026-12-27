package main

import (
	"io"
	"strings"
	"testing"
	"time"
)

func TestParseFlagsDefaults(t *testing.T) {
	cfg, reset, pack, layouts, err := parseFlags(nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	if reset || pack || layouts || !cfg.Start.Equal(want) || cfg.Days != 7 || cfg.Servers != 50 ||
		cfg.Interval != 5*time.Second || cfg.Seed != 1 {
		t.Fatalf("unexpected defaults: %+v reset=%v", cfg, reset)
	}
}

func TestParseFlagsInvalid(t *testing.T) {
	for _, args := range []string{
		"-days 0", "-days -1", "-servers 0", "-seed 0",
		"-interval 0s", "-interval -5s", "-interval 1500ms", "-interval 7s", "-interval 48h",
		"-pack -reset", "-layouts -reset", "-layouts -pack", "-end tomorrow", "-end 2026-13-01", "extra", "-unknown",
	} {
		if _, _, _, _, err := parseFlags(strings.Fields(args), io.Discard); err == nil {
			t.Errorf("%q: expected an error", args)
		}
	}
}
