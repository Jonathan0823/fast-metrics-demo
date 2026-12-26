# Plan

A small case study of what makes dashboards slow and how to fix it. It uses generated server-monitoring data. It isn't a Grafana replacement.

## Modes

1. **Raw**: read every row, send every point.
2. **Daily arrays**: read one row per server per day, send every point.
3. **Daily arrays + LTTB**: read one row per day, send about 1,000 points.
4. **+ Streaming**: the same, but LTTB runs while reading, so the range is never in memory at once.
5. **+ Packed bytes**: the same, from days stored as blocks of 2-byte numbers.

## Build order

1. Database and data generator
2. Gin API: `GET /api/metrics?server=1&metric=cpu&from=...&to=...&mode=raw`
3. One page with a chart (uPlot), pickers and timings
4. Benchmark on 30 days: speed, memory and CPU
5. README (done) and video

**Next ideas:** keep raw rows for 7 days only, in daily partitions, and a per-minute min/max table for ranges of many months.

**Later / left out:** custom dashboards, alerts, logins, live updates.
