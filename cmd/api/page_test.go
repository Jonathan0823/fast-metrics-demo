package main

import (
	"net/http"
	"strings"
	"testing"
)

// The page needs no database, so no pool is needed.
func TestPage(t *testing.T) {
	router := newRouter(nil)
	for path, contentType := range map[string]string{
		"/":                               "text/html",
		"/style.css":                      "text/css",
		"/app.js":                         "text/javascript",
		"/chart.js":                       "text/javascript",
		"/lib/timing.js":                  "text/javascript",
		"/favicon.svg":                    "image/svg+xml",
		"/vendor/uplot/uPlot.iife.min.js": "text/javascript",
		"/vendor/uplot/uPlot.min.css":     "text/css",
		"/vendor/uplot/LICENSE":           "text/plain",
	} {
		rec := get(router, path)
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Errorf("%s: got %d", path, rec.Code)
		}
		if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, contentType) {
			t.Errorf("%s: content type %q, want %s", path, got, contentType)
		}
		if rec.Header().Get("Content-Security-Policy") != csp || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: headers %v", path, rec.Header())
		}
	}

	for _, path := range []string{"/test/lib.test.js", "/web.go", "/lib/", "/nothing"} {
		if rec := get(router, path); rec.Code != http.StatusNotFound {
			t.Errorf("%s: got %d, want 404", path, rec.Code)
		}
	}

	// API routes still answer, and replies are never cached.
	rec := get(router, "/api/metrics")
	if rec.Code != http.StatusBadRequest || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("/api/metrics: got %d %v", rec.Code, rec.Header())
	}
}
