# Plan

A small case study of what makes dashboards slow and how to fix it. It uses generated server-monitoring data. It isn't a Grafana replacement.

## Modes

1. **Raw**: read every row, send every point.
2. **Daily arrays**: read one row per server per day, send every point.
3. **Daily arrays + LTTB**: read one row per day, send about 1,000 points.
4. **Optimized**: one-minute summary for ranges over 2 days + LTTB, with the min-max range shaded.

## Build order

1. Database and data generator
2. Gin API: `GET /api/metrics?server=1&metric=cpu&from=...&to=...&mode=raw`
3. One page with a chart (uPlot), pickers and timings (current)
4. Benchmark on 90 days
5. README and video

The one-minute summary is added only after modes 1-3 are measured.

**Later / left out:** custom dashboards, alerts, logins, live updates.
