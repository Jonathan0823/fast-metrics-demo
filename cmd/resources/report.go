package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// result is one measured case.
type result struct {
	mode                string
	users               int
	idleKB, peakKB      int
	apiCPU, databaseCPU float64 // ms per request
	median, p95         float64 // latency in ms
	perSecond           float64
}

// percentile uses the nearest rank method, as cmd/bench does. values must not be
// empty.
func percentile(values []float64, p int) float64 {
	sorted := slices.Sorted(slices.Values(values))
	rank := int(math.Ceil(float64(p*len(sorted)) / 100))
	return sorted[max(rank, 1)-1]
}

// megabytes turns the kB of /proc, which are 1024 bytes, into MB.
func megabytes(kb int) float64 { return float64(kb) * 1024 / 1e6 }

// table is the Markdown table for one range. database adds the PostgreSQL column.
func table(days int, results []result, database bool) string {
	var out strings.Builder
	unit := "days"
	if days == 1 {
		unit = "day"
	}
	fmt.Fprintf(&out, "\n## Last %d %s\n\n", days, unit)

	row := func(cells []string) { out.WriteString("| " + strings.Join(cells, " | ") + " |\n") }
	header := []string{"Mode", "Users", "Idle RSS", "Peak RSS", "API CPU per request"}
	if database {
		header = append(header, "PostgreSQL CPU per request")
	}
	header = append(header, "Latency (median)", "Latency (95th percentile)", "Requests/s")
	row(header)
	out.WriteString("|---|" + strings.Repeat("---:|", len(header)-1) + "\n")

	ms := func(v float64) string { return fmt.Sprintf("%.1f ms", v) }
	for _, r := range results {
		cells := []string{r.mode, fmt.Sprint(r.users),
			fmt.Sprintf("%.1f MB", megabytes(r.idleKB)), fmt.Sprintf("%.1f MB", megabytes(r.peakKB)), ms(r.apiCPU)}
		if database {
			cells = append(cells, ms(r.databaseCPU))
		}
		row(append(cells, ms(r.median), ms(r.p95), fmt.Sprintf("%.1f", r.perSecond)))
	}
	return out.String()
}
