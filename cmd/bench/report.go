package main

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// percentile uses the nearest rank method: with n values sorted from small to
// large, the p-th percentile is the value at position ceil(p/100 * n), counting
// from 1. It is always one of the values. values must not be empty.
func percentile(values []float64, p int) float64 {
	sorted := slices.Sorted(slices.Values(values))
	rank := int(math.Ceil(float64(p*len(sorted)) / 100))
	return sorted[max(rank, 1)-1]
}

// median is the 50th percentile: for an even count, the lower of the two middle
// values.
func median(values []float64) float64 { return percentile(values, 50) }

// rotate starts each round with a different item.
func rotate(items []string, round int) []string {
	first := round % len(items)
	return append(slices.Clone(items[first:]), items[:first]...)
}

// spread picks count positions out of total, evenly spaced from the first one.
func spread(total, count int) []int {
	positions := make([]int, count)
	for i := range positions {
		positions[i] = i * total / count
	}
	return positions
}

// labels are the names in the report of the modes not shown as they are.
var labels = map[string]string{
	"raw_lttb":  "Raw rows + LTTB",
	"by_day":    "Partitioned by day + LTTB",
	"by_server": "Partitioned by server + LTTB",
	"timescale": "TimescaleDB + LTTB",
}

func label(mode string) string {
	if name, ok := labels[mode]; ok {
		return name
	}
	return mode
}

// table is the Markdown table for one range. The modes are compared to raw, or
// to the first one if raw is not among them.
func table(days int, modes []string, samples map[string][]sample) string {
	base := modes[0]
	if slices.Contains(modes, "raw") {
		base = "raw"
	}
	var out strings.Builder
	fmt.Fprintf(&out, "\n## Last %s\n\n", dayCount(days))
	fmt.Fprintf(&out, "| Mode | Rows read | Points sent | Download size | Database (median) | Total (median) | Total (95th percentile) | vs %s |\n", label(base))
	out.WriteString("|---|---:|---:|---:|---:|---:|---:|---|\n")

	// column takes one number from each of a mode's samples.
	column := func(mode string, field func(sample) float64) []float64 {
		values := make([]float64, len(samples[mode]))
		for i, s := range samples[mode] {
			values[i] = field(s)
		}
		return values
	}
	total := func(s sample) float64 { return s.totalMS }
	baseTotal := median(column(base, total))
	for _, mode := range modes {
		totals := column(mode, total)
		compared := "-"
		if mode != base {
			compared = versus(label(base), baseTotal, median(totals))
		}
		fmt.Fprintf(&out, "| %s | %s | %s | %s | %.1f ms | %.1f ms | %.1f ms | %s |\n",
			label(mode),
			formatCount(int(median(column(mode, func(s sample) float64 { return float64(s.rows) })))),
			formatCount(int(median(column(mode, func(s sample) float64 { return float64(s.points) })))),
			formatBytes(int(median(column(mode, func(s sample) float64 { return float64(s.bytes) })))),
			median(column(mode, func(s sample) float64 { return s.databaseMS })),
			median(totals), percentile(totals, 95), compared)
	}
	return out.String()
}

func dayCount(days int) string {
	if days == 1 {
		return "1 day"
	}
	return fmt.Sprintf("%d days", days)
}

// formatCount puts commas between thousands: 17280 is "17,280".
func formatCount(n int) string {
	text := strconv.Itoa(n)
	for i := len(text) - 3; i > 0; i -= 3 {
		text = text[:i] + "," + text[i:]
	}
	return text
}

// formatBytes and versus word things the same way as the page.
func formatBytes(bytes int) string {
	switch {
	case bytes < 1000:
		return fmt.Sprintf("%d B", bytes)
	case bytes < 1e6:
		return fmt.Sprintf("%.1f kB", float64(bytes)/1000)
	}
	return fmt.Sprintf("%.2f MB", float64(bytes)/1e6)
}

func versus(base string, baseTotal, total float64) string {
	times, word := baseTotal/total, "faster"
	if total > baseTotal {
		times, word = total/baseTotal, "slower"
	}
	text := fmt.Sprintf("%.1f", times)
	if times >= 10 {
		text = fmt.Sprintf("%.0f", times)
	}
	if text == "1.0" {
		return "about the same as " + base
	}
	return fmt.Sprintf("%s× %s than %s", text, word, base)
}
