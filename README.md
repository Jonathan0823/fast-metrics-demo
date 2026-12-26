# fast-metrics-demo

This isn't a Grafana replacement. It's a small case study of what makes dashboards slow and how to fix it.

It uses generated server-monitoring data (CPU, memory, response time) in plain PostgreSQL. The plan is in [docs/plan.md](docs/plan.md) and the decisions are in [docs/decisions.md](docs/decisions.md).

So far steps 1 to 4 exist: the database tables, a data generator, the daily array table, an HTTP API, a page with a chart and a benchmark command.

## Results

One server's CPU chart over HTTP, from 30 days of data: 25.8 million raw rows, or 1,500 daily rows. The tables use 2.1 GB and 317 MB, indexes included.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/results-dark.svg">
  <img src="docs/results-light.svg" width="800" alt="Bar chart of load times for raw rows, daily arrays, and daily arrays with LTTB. 1 day: 13.0, 4.9 and 3.0 ms. 7 days: 128, 22.5 and 8.5 ms. 30 days: 691, 85.5 and 28.3 ms. Download for 30 days: 10.7 MB, 10.7 MB and 21 kB.">
</picture>

<details>
<summary>All the numbers</summary>

### Last 1 day

| Mode | Rows read | Points sent | Download size | Database (median) | Total (median) | Total (95th percentile) | vs raw |
|---|---:|---:|---:|---:|---:|---:|---|
| Raw rows | 17,160 | 17,160 | 354.1 kB | 9.8 ms | 13.0 ms | 14.7 ms | - |
| Daily arrays | 1 | 17,160 | 354.1 kB | 1.7 ms | 4.9 ms | 5.8 ms | 2.6× faster than raw |
| Daily arrays + LTTB | 1 | 1,000 | 20.8 kB | 1.6 ms | 3.0 ms | 3.6 ms | 4.3× faster than raw |

### Last 7 days

| Mode | Rows read | Points sent | Download size | Database (median) | Total (median) | Total (95th percentile) | vs raw |
|---|---:|---:|---:|---:|---:|---:|---|
| Raw rows | 120,330 | 120,330 | 2.49 MB | 112.6 ms | 128.3 ms | 135.0 ms | - |
| Daily arrays | 7 | 120,330 | 2.49 MB | 6.3 ms | 22.5 ms | 25.4 ms | 5.7× faster than raw |
| Daily arrays + LTTB | 7 | 1,000 | 20.8 kB | 6.4 ms | 8.5 ms | 10.1 ms | 15× faster than raw |

### Last 30 days

| Mode | Rows read | Points sent | Download size | Database (median) | Total (median) | Total (95th percentile) | vs raw |
|---|---:|---:|---:|---:|---:|---:|---|
| Raw rows | 515,789 | 515,789 | 10.66 MB | 627.8 ms | 691.2 ms | 719.9 ms | - |
| Daily arrays | 30 | 515,789 | 10.66 MB | 24.1 ms | 85.5 ms | 92.6 ms | 8.1× faster than raw |
| Daily arrays + LTTB | 30 | 1,000 | 20.6 kB | 24.5 ms | 28.3 ms | 32.2 ms | 24× faster than raw |

</details>

**Why raw is slow even with an index.** Rows are stored in the order they arrive, so one server's readings are spread over almost the whole table. The index says where they are, but PostgreSQL still has to visit nearly every block. The daily table keeps a server's day together.

**What each step does.** Daily arrays cut the database time. LTTB cuts the download. For one day of data the difference is only about 10 ms, so it matters most for long ranges.

**How it was measured.** 5 servers, 20 runs each per mode and range, after 3 warm-ups, one request at a time. API, database and benchmark on one machine: Intel Core i5-12400F, WSL2 with 8 GB of memory, PostgreSQL 17.11 with 128 MB `shared_buffers` and 4 MB `work_mem`. There is no real network in between, and drawing the chart is not included. Your numbers will differ.

## How it works

The same readings are stored twice: once as raw rows, and once packed into one row per server per day. Each mode takes a different path to the same chart. The numbers are for one server over 30 days.

```mermaid
flowchart TD
    raw[("readings<br/>one row per reading")]
    daily[("readings_daily<br/>one row per server per day")]
    raw -->|"packed once per day"| daily
    raw -->|"Raw rows<br/>reads about 516,000 rows"| all["Send every point<br/>10.7 MB"]
    daily -->|"Daily arrays<br/>reads 30 rows"| all
    daily -->|"Daily arrays + LTTB<br/>reads 30 rows"| lttb["LTTB keeps 1,000 points<br/>21 kB"]
    all --> chart["Chart in the browser"]
    lttb --> chart
```

### 1. Pack a day into one row

Readings come every 5 seconds, so a value's position in the array gives its time. A missing reading is stored as `NULL`. Without it, every later value would move to the wrong time.

```mermaid
flowchart LR
    rows["<b>readings</b>, one row each<br/>00:00:00, CPU 21<br/>00:00:05, CPU 23<br/>00:00:10, missing<br/>00:00:15, CPU 22"]
    row["<b>readings_daily</b>, one row<br/>21, 23, NULL, 22, ...<br/>17,280 positions per day"]
    rows --> row
```

No reading is lost in this step. PostgreSQL just has far fewer rows to find.

### 2. Keep only the points that shape the line

A chart is only about 1,000 pixels wide, so it can't show 516,000 separate points. LTTB (Largest-Triangle-Three-Buckets) picks 1,000 real readings that keep the line's shape.

```mermaid
flowchart TD
    split["Keep the first and last points<br/>Split the rest into 998 groups"]
    triangle["In each group, make a triangle from:<br/>the last point kept,<br/>each point in this group,<br/>the average of the next group"]
    pick["Keep the point with<br/>the biggest triangle"]
    done["1,000 points, ready to draw"]
    split --> triangle --> pick
    pick -->|"next group"| triangle
    pick -->|"no groups left"| done
```

A big triangle means the line changes a lot at that point, so spikes tend to survive. Plain averaging would flatten them.

## What you need

- Go (the version in `go.mod` or newer)
- Podman (Docker works the same way)

## Start PostgreSQL

If you don't have a PostgreSQL container yet:

```sh
podman run -d --name fast-metrics-pg \
  -e POSTGRES_USER=fast_metrics \
  -e POSTGRES_PASSWORD=fast_metrics \
  -e POSTGRES_DB=fast_metrics \
  -p 127.0.0.1:5432:5432 \
  docker.io/library/postgres:17-alpine
```

If you already have one, start it and create a separate database for this project (replace `pgsql` and `postgres` with your container and admin user):

```sh
podman start pgsql
podman exec pgsql psql -U postgres -c "CREATE ROLE fast_metrics LOGIN PASSWORD 'fast_metrics'"
podman exec pgsql psql -U postgres -c "CREATE DATABASE fast_metrics OWNER fast_metrics"
```

The password is only for local use.

## Generate the data

```sh
go run ./cmd/generate
```

The defaults are 7 days, 50 servers, one reading every 5 seconds, ending before 2026-12-01 (UTC). To replace data that is already there, add `-reset`, which drops only this project's four tables.

```sh
go run ./cmd/generate -reset -days 2 -servers 5 -interval 30s -seed 7 -end 2026-12-01
```

Set `DATABASE_URL` to use another database. The default is `postgres://fast_metrics:fast_metrics@localhost:5432/fast_metrics?sslmode=disable`.

The same seed and flags always give the same data.

## Run the API and open the page

```sh
go run ./cmd/api
```

Then open http://127.0.0.1:8080.

It listens on `127.0.0.1:8080` (set `ADDR` to change it) and uses the same `DATABASE_URL` as the generator. Stop it with Ctrl+C.

```sh
curl 'http://127.0.0.1:8080/api/info'
curl 'http://127.0.0.1:8080/api/metrics?server=1&metric=cpu&from=2026-11-24T00:00:00Z&to=2026-12-01T00:00:00Z&mode=raw'
curl 'http://127.0.0.1:8080/api/metrics?server=1&metric=memory&from=2026-11-25T06:00:00Z&to=2026-11-26T18:00:00Z&mode=daily'
curl 'http://127.0.0.1:8080/api/metrics?server=1&metric=response_ms&from=2026-11-24T00:00:00Z&to=2026-12-01T00:00:00Z&mode=lttb'
```

| Parameter | Values |
|---|---|
| `server` | A server number from `/api/info` |
| `metric` | `cpu`, `memory` or `response_ms` |
| `from`, `to` | RFC 3339 times; `from` is included, `to` is not. Write a `+` offset as `%2B` |
| `mode` | `raw` (one row per reading), `daily` (one row per day) or `lttb` (daily, cut to at most 1000 points) |

The reply holds `times` (unix seconds) and `values` side by side, with missing readings left out, and `stats`: query and processing time, rows and points read, and points sent.

## The page

The page is plain HTML, CSS and JavaScript in [web/](web/), built into the binary, so there is no build step for it. Charts are drawn with [uPlot](https://github.com/leeoniya/uPlot) 1.6.32, copied into [web/vendor/uplot/](web/vendor/uplot/) with its licence. It loads nothing from other sites. After changing a file in `web/`, restart the API.

Pick a server, a metric and a range, then switch between the modes, or press **Compare all**. The selection is kept in the URL.

**Compare all** runs the modes one at a time: one unmeasured warm-up each, then 5 rounds with a different mode first each time. For each mode it shows the run with the median total.

The timings are measured in your browser, from the start of the request until the chart is on screen:

| Part | What it is |
|---|---|
| Database | Query, receive and decode, as reported by the API |
| LTTB | Cutting the points down, as reported by the API |
| Server, download and parsing | The rest of the request, plus reading the JSON |
| Drawing | Preparing the data and the chart until it is painted, including the wait for the next screen frame |

A load is not timed if the tab is hidden, because a hidden tab does not paint.

**Gaps.** The API leaves missing readings out. In the raw and daily modes the line breaks where two points are more than 1.5 intervals apart. LTTB points are unevenly spaced, so a long distance between two of them does not prove a gap: in that mode no breaks are added, and a missing stretch is drawn as a straight line.

## Benchmark

The results use 30 days of data. This replaces the data that is there:

```sh
go run ./cmd/generate -reset -days 30
```

With the API running, in a second terminal:

```sh
go run ./cmd/bench > results.md
```

The tables, one per range, go to standard output and the progress to standard error. Ctrl+C stops it without printing a table.

| Flag | Default | Meaning |
|---|---|---|
| `-url` | `http://127.0.0.1:8080` | The running API |
| `-runs` | 20 | Measured runs per server, mode and range |
| `-warmup` | 3 | Unmeasured runs of each mode before them |
| `-servers` | 5 | Servers to measure, spread evenly over all of them |
| `-days` | `1,7,30` | Ranges, each ending where the data ends |
| `-metric` | `cpu` | `cpu`, `memory` or `response_ms` |

It sends one request at a time over a reused connection, without compression, and rotates which mode goes first. Once per server and range it checks that raw and daily return the same points. Any failed request stops it.

**Measured:** the time from just before a request is sent until the whole reply has been read, and the database time the API reports. The medians and 95th percentiles (nearest rank) are over the runs of all measured servers.

**Not measured:** reading the JSON and drawing the chart; the page measures those. Warm-ups and repeat runs benefit from caching, so this is not the time of a first load from disk.

## Tables

| Table | What it holds |
|---|---|
| `servers` | One row per server |
| `readings` | One row per server per timestamp, stored in the order it would arrive |
| `readings_daily` | One row per server per day, one array per metric; a missing reading is NULL |
| `dataset` | One row describing what was generated |

## Tests

```sh
go test ./...
node --test    # the page's pure functions; needs Node 24, no packages
```

The database tests use their own temporary schema and are skipped if the database can't be reached.

## Licence

[MIT](LICENSE)
