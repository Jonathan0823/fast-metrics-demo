# fast-metrics-demo

This isn't a Grafana replacement. It's a small case study of what makes dashboards slow and how to fix it.

It uses generated server-monitoring data (CPU, memory, response time) in plain PostgreSQL. The plan is in [docs/plan.md](docs/plan.md) and the decisions are in [docs/decisions.md](docs/decisions.md).

It loads the same chart in five ways. Each one after the first changes one thing, so you can see what that change is worth. A sixth one uses [TimescaleDB](#what-about-partitioning-or-timescaledb) instead of the daily tables. There is a data generator, an HTTP API, a page to compare the modes, and two benchmark commands.

## Results

One server's CPU chart over HTTP, from 30 days of data: 25.8 million raw rows, or 1,500 rows with one day each.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/results-dark.svg">
  <img src="docs/results-light.svg" width="800" alt="Bar chart of load times for six modes. 1 day: Raw rows 13.5 ms, Daily arrays 4.8 ms, Daily arrays + LTTB 3 ms, + Streaming 2.6 ms, + Packed bytes 1.9 ms, TimescaleDB + LTTB 5.9 ms. 7 days: Raw rows 130.5 ms, Daily arrays 21.5 ms, Daily arrays + LTTB 8 ms, + Streaming 7 ms, + Packed bytes 3.5 ms, TimescaleDB + LTTB 29.5 ms. 30 days: Raw rows 679 ms, Daily arrays 84.2 ms, Daily arrays + LTTB 27.9 ms, + Streaming 23.3 ms, + Packed bytes 9.3 ms, TimescaleDB + LTTB 113 ms.">
</picture>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/resources-dark.svg">
  <img src="docs/resources-light.svg" width="800" alt="Bar charts. Peak API memory with 10 users: Raw rows 575 MB, Daily arrays 559 MB, Daily arrays + LTTB 248 MB, + Streaming 30 MB, + Packed bytes 26 MB, TimescaleDB + LTTB 268 MB. Storage for 30 days: raw rows 2,059 MB, daily arrays 317 MB, packed bytes 160 MB, TimescaleDB 247 MB.">
</picture>

<details>
<summary>All the numbers</summary>

### Last 1 day

| Mode | Rows read | Points sent | Download size | Database (median) | Total (median) | Total (95th percentile) | vs raw |
|---|---:|---:|---:|---:|---:|---:|---|
| Raw rows | 17,160 | 17,160 | 354.1 kB | 10.2 ms | 13.5 ms | 15.6 ms | - |
| Daily arrays | 1 | 17,160 | 354.1 kB | 1.5 ms | 4.8 ms | 5.7 ms | 2.8× faster than raw |
| Daily arrays + LTTB | 1 | 1,000 | 20.8 kB | 1.5 ms | 3.0 ms | 3.6 ms | 4.5× faster than raw |
| + Streaming | 1 | 994 | 20.6 kB | 1.3 ms | 2.6 ms | 3.2 ms | 5.2× faster than raw |
| + Packed bytes | 1 | 994 | 16.9 kB | 0.7 ms | 1.9 ms | 2.3 ms | 7.2× faster than raw |
| TimescaleDB + LTTB | 17,160 | 1,000 | 20.8 kB | 4.5 ms | 5.9 ms | 7.1 ms | 2.3× faster than raw |

### Last 7 days

| Mode | Rows read | Points sent | Download size | Database (median) | Total (median) | Total (95th percentile) | vs raw |
|---|---:|---:|---:|---:|---:|---:|---|
| Raw rows | 120,330 | 120,330 | 2.49 MB | 114.5 ms | 130.5 ms | 136.8 ms | - |
| Daily arrays | 7 | 120,330 | 2.49 MB | 5.8 ms | 21.5 ms | 23.6 ms | 6.1× faster than raw |
| Daily arrays + LTTB | 7 | 1,000 | 20.8 kB | 5.9 ms | 8.0 ms | 9.1 ms | 16× faster than raw |
| + Streaming | 7 | 1,000 | 20.8 kB | 5.6 ms | 7.0 ms | 8.2 ms | 19× faster than raw |
| + Packed bytes | 7 | 1,000 | 17.0 kB | 2.3 ms | 3.5 ms | 4.2 ms | 37× faster than raw |
| TimescaleDB + LTTB | 120,330 | 1,000 | 20.8 kB | 27.6 ms | 29.5 ms | 37.6 ms | 4.4× faster than raw |

### Last 30 days

| Mode | Rows read | Points sent | Download size | Database (median) | Total (median) | Total (95th percentile) | vs raw |
|---|---:|---:|---:|---:|---:|---:|---|
| Raw rows | 515,789 | 515,789 | 10.66 MB | 619.3 ms | 679.0 ms | 706.5 ms | - |
| Daily arrays | 30 | 515,789 | 10.66 MB | 24.3 ms | 84.2 ms | 90.0 ms | 8.1× faster than raw |
| Daily arrays + LTTB | 30 | 1,000 | 20.6 kB | 24.5 ms | 27.9 ms | 32.6 ms | 24× faster than raw |
| + Streaming | 30 | 1,000 | 20.6 kB | 21.8 ms | 23.3 ms | 26.7 ms | 29× faster than raw |
| + Packed bytes | 30 | 1,000 | 16.9 kB | 7.9 ms | 9.3 ms | 10.0 ms | 73× faster than raw |
| TimescaleDB + LTTB | 515,789 | 1,000 | 20.6 kB | 110.1 ms | 113.1 ms | 123.7 ms | 6.0× faster than raw |

### Memory and CPU, 30 days, 1 user

| Mode | Users | Idle RSS | Peak RSS | API CPU per request | PostgreSQL CPU per request | Latency (median) | Latency (95th percentile) | Requests/s |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Raw rows | 1 | 16.1 MB | 93.1 MB | 169.9 ms | 1520.7 ms | 682.4 ms | 705.0 ms | 1.5 |
| Daily arrays | 1 | 16.1 MB | 88.6 MB | 74.9 ms | 21.6 ms | 77.8 ms | 82.5 ms | 13.2 |
| Daily arrays + LTTB | 1 | 16.4 MB | 46.0 MB | 19.7 ms | 22.0 ms | 25.1 ms | 28.1 ms | 40.0 |
| + Streaming | 1 | 16.2 MB | 21.4 MB | 11.7 ms | 21.5 ms | 22.8 ms | 24.6 ms | 44.2 |
| + Packed bytes | 1 | 16.2 MB | 21.1 MB | 8.3 ms | 3.2 ms | 9.0 ms | 11.8 ms | 107.5 |
| TimescaleDB + LTTB | 1 | 16.2 MB | 45.5 MB | 90.3 ms | 109.4 ms | 111.1 ms | 122.7 ms | 8.9 |

### Memory and CPU, 30 days, 10 users

PostgreSQL's parallel workers were turned off for this table.

| Mode | Users | Idle RSS | Peak RSS | API CPU per request | PostgreSQL CPU per request | Latency (median) | Latency (95th percentile) | Requests/s |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Raw rows | 10 | 16.1 MB | 574.7 MB | 193.7 ms | 1308.3 ms | 1564.4 ms | 1646.1 ms | 6.4 |
| Daily arrays | 10 | 16.3 MB | 559.0 MB | 116.5 ms | 38.3 ms | 174.6 ms | 210.9 ms | 56.1 |
| Daily arrays + LTTB | 10 | 16.1 MB | 247.6 MB | 26.5 ms | 37.5 ms | 64.1 ms | 88.5 ms | 149.2 |
| + Streaming | 10 | 16.1 MB | 30.1 MB | 20.7 ms | 37.2 ms | 58.2 ms | 80.9 ms | 162.9 |
| + Packed bytes | 10 | 16.1 MB | 25.9 MB | 18.1 ms | 3.9 ms | 26.7 ms | 35.2 ms | 356.8 |
| TimescaleDB + LTTB | 10 | 15.9 MB | 268.2 MB | 112.7 ms | 131.6 ms | 237.4 ms | 294.8 ms | 41.3 |

</details>

**Why raw is slow even with an index.** Rows are stored in the order they arrive, so one server's readings are spread over almost the whole table. The index says where they are, but PostgreSQL still has to visit nearly every block. The daily table keeps a server's day together.

**What each step does.**

- **Daily arrays** cut the database time, because there are far fewer rows to find.
- **LTTB** cuts the download from 10.7 MB to about 21 kB for 30 days.
- **Streaming** cuts the API's memory. It is only a little faster.
- **Packed bytes** cut PostgreSQL's CPU time from about 22 ms to 3 ms per request, and halve the storage of the daily arrays.

For one day of data, raw and packed are only about 12 ms apart, so all of this matters most for long ranges.

**The TimescaleDB rows were added later**, with the same commands on the same machine. The daily arrays + LTTB mode was measured again next to them as a check, and its results were close: 24.7 ms for 30 days instead of 27.9 ms, and 246 MB with 10 users instead of 248 MB.

**How speed was measured.** 5 servers, 20 runs each per mode and range, after 3 warm-ups, one request at a time. API, database and benchmark on one machine: Intel Core i5-12400F, WSL2 with 8 GB of memory, PostgreSQL 17.11 with 128 MB `shared_buffers` and 4 MB `work_mem`. There is no real network in between, and drawing the chart is not included. Your numbers will differ.

**How memory and CPU were measured.** 100 requests per mode, each mode in a fresh API process, on the same machine. With 10 users, raw mode failed at first: its parallel queries used up the container's 64 MB of shared memory. So the 10-user runs, for every mode, have parallel workers turned off (`max_parallel_workers_per_gather=0`). Don't compare those times with the 1-user ones.

## What about partitioning or TimescaleDB?

The same readings in other table layouts. Every row here ends with the same LTTB step and sends about 1,000 points, so only the storage differs.

| Layout | 1 day | 7 days | 30 days | Storage |
|---|---:|---:|---:|---:|
| Raw rows | 11.7 ms | 119.2 ms | 647.0 ms | 2,059 MB |
| Partitioned by day | 11.5 ms | 143.4 ms | 634.7 ms | 2,061 MB |
| Partitioned by server | 7.5 ms | 41.6 ms | 163.5 ms | 2,062 MB |
| TimescaleDB, compressed | 5.9 ms | 29.5 ms | 113.1 ms | 247 MB |
| Daily arrays | 3.0 ms | 7.8 ms | 24.7 ms | 317 MB |
| Packed bytes, streaming | 2.1 ms | 3.7 ms | 9.4 ms | 160 MB |

- **Partitioning by day** doesn't help this chart. The index already finds the right server and dates, and inside each day the servers are still mixed together. For server 1 over 30 days, PostgreSQL reads about 165,600 blocks (8 kB each) with or without it. It does make deleting old days easy.
- **Partitioning by server** keeps one server's rows together, so the same chart needs about 5,300 blocks.
- **TimescaleDB** is grouped by server here, and its compression packs up to 1,000 readings into one row. It is the fastest layout that you can still query as normal rows, but it has to turn them back into 516,000 rows for the API.

TimescaleDB Toolkit also has its own `lttb()` function, which would run inside the database. It is a separate extension and isn't tested here.

<details>
<summary>All the numbers</summary>

### Last 1 day

| Mode | Rows read | Points sent | Download size | Database (median) | Total (median) | Total (95th percentile) | vs raw + LTTB |
|---|---:|---:|---:|---:|---:|---:|---|
| Raw rows + LTTB | 17,160 | 1,000 | 20.8 kB | 10.2 ms | 11.7 ms | 14.0 ms | - |
| Partitioned by day + LTTB | 17,160 | 1,000 | 20.8 kB | 10.0 ms | 11.5 ms | 13.7 ms | about the same |
| Partitioned by server + LTTB | 17,160 | 1,000 | 20.8 kB | 6.1 ms | 7.5 ms | 9.1 ms | 1.5× faster |
| TimescaleDB + LTTB | 17,160 | 1,000 | 20.8 kB | 4.5 ms | 5.9 ms | 7.1 ms | 2.0× faster |
| Daily arrays + LTTB | 1 | 1,000 | 20.8 kB | 1.6 ms | 3.0 ms | 3.7 ms | 3.9× faster |
| + Streaming | 1 | 994 | 20.6 kB | 1.5 ms | 2.8 ms | 3.4 ms | 4.2× faster |
| + Packed bytes | 1 | 994 | 16.9 kB | 0.8 ms | 2.1 ms | 2.7 ms | 5.5× faster |

### Last 7 days

| Mode | Rows read | Points sent | Download size | Database (median) | Total (median) | Total (95th percentile) | vs raw + LTTB |
|---|---:|---:|---:|---:|---:|---:|---|
| Raw rows + LTTB | 120,330 | 1,000 | 20.8 kB | 117.3 ms | 119.2 ms | 126.8 ms | - |
| Partitioned by day + LTTB | 120,330 | 1,000 | 20.8 kB | 141.4 ms | 143.4 ms | 154.0 ms | 1.2× slower |
| Partitioned by server + LTTB | 120,330 | 1,000 | 20.8 kB | 39.7 ms | 41.6 ms | 48.2 ms | 2.9× faster |
| TimescaleDB + LTTB | 120,330 | 1,000 | 20.8 kB | 27.6 ms | 29.5 ms | 37.6 ms | 4.0× faster |
| Daily arrays + LTTB | 7 | 1,000 | 20.8 kB | 5.9 ms | 7.8 ms | 8.8 ms | 15× faster |
| + Streaming | 7 | 1,000 | 20.8 kB | 5.3 ms | 6.7 ms | 7.8 ms | 18× faster |
| + Packed bytes | 7 | 1,000 | 17.0 kB | 2.3 ms | 3.7 ms | 4.7 ms | 33× faster |

### Last 30 days

| Mode | Rows read | Points sent | Download size | Database (median) | Total (median) | Total (95th percentile) | vs raw + LTTB |
|---|---:|---:|---:|---:|---:|---:|---|
| Raw rows + LTTB | 515,789 | 1,000 | 20.6 kB | 643.9 ms | 647.0 ms | 677.6 ms | - |
| Partitioned by day + LTTB | 515,789 | 1,000 | 20.6 kB | 631.3 ms | 634.7 ms | 662.9 ms | about the same |
| Partitioned by server + LTTB | 515,789 | 1,000 | 20.6 kB | 160.4 ms | 163.5 ms | 183.9 ms | 4.0× faster |
| TimescaleDB + LTTB | 515,789 | 1,000 | 20.6 kB | 110.1 ms | 113.1 ms | 123.7 ms | 5.7× faster |
| Daily arrays + LTTB | 30 | 1,000 | 20.6 kB | 21.5 ms | 24.7 ms | 27.1 ms | 26× faster |
| + Streaming | 30 | 1,000 | 20.6 kB | 20.7 ms | 22.1 ms | 25.3 ms | 29× faster |
| + Packed bytes | 30 | 1,000 | 16.9 kB | 8.0 ms | 9.4 ms | 11.4 ms | 69× faster |

</details>

To run it yourself, [generate 30 days of data](#benchmark), then build the three copies. They need about 4.4 GB more:

```sh
go run ./cmd/generate -layouts
go run ./cmd/api
```

And in a second terminal:

```sh
go run ./cmd/bench -modes raw_lttb,by_day,by_server,timescale,lttb,stream,packed
```

The TimescaleDB copy is skipped if the extension isn't in the database. In that case, leave `timescale` out of `-modes`. The results used TimescaleDB 2.32.0 on PostgreSQL 17.11, on the same machine and with the same method as [above](#results).

## How it works

The same readings are stored three times here, so the modes can be compared. A real system needs only one of the two daily tables. Each mode takes a different path to the same chart. The numbers are for one server over 30 days.

```mermaid
flowchart TD
    raw[("readings<br/>one row per reading")]
    daily[("readings_daily<br/>one array per day")]
    packed[("readings_packed<br/>one byte block per day")]
    raw -->|"once per day"| daily
    daily -->|"once per day"| packed
    raw -->|"Raw rows<br/>516,000 rows"| all["Send every point<br/>10.7 MB"]
    daily -->|"Daily arrays<br/>30 rows"| all
    daily -->|"+ LTTB<br/>30 rows"| lttb["Collect all points,<br/>then LTTB"]
    daily -->|"+ Streaming<br/>30 rows"| stream["LTTB while reading,<br/>one day at a time"]
    packed -->|"+ Packed bytes<br/>30 rows"| stream
    all --> chart["Chart in the browser"]
    lttb -->|"1,000 points"| chart
    stream -->|"1,000 points"| chart
```

### 1. Pack a day into one row

Readings come every 5 seconds, so a value's position in the array gives its time. A missing reading is stored as `NULL`. Without it, every later value would move to the wrong time.

```mermaid
flowchart LR
    rows["<b>readings</b><br/>0 s: 21<br/>5 s: 23<br/>10 s: missing<br/>15 s: 22"]
    row["<b>readings_daily</b><br/>21, 23,<br/>NULL, 22, ..."]
    rows -->|"one row per day"| row
```

A full day has 17,280 positions in one row. No reading is lost in this step. PostgreSQL just has far fewer rows to find.

### 2. Keep only the points that shape the line

A chart is only about 1,000 pixels wide, so it can't show 516,000 separate points. LTTB (Largest-Triangle-Three-Buckets) picks 1,000 real readings that keep the line's shape.

```mermaid
flowchart TD
    A["Keep the first and last points"] --> B["Split the rest into 998 groups"]
    B --> C["Go through the groups in order"]
    C --> D["Keep the point with the biggest triangle in each group"]
    D --> E["1,000 points, ready to draw"]
```

Each triangle has three corners: the last point kept, a point in this group, and the average of the next group.

A big triangle means the line changes a lot at that point, so spikes tend to survive. Plain averaging would flatten them.

### 3. Do it while reading

The LTTB mode first collects all 516,000 points in memory, then throws most of them away. But LTTB only ever looks at the last point it kept, the current group and the next group. So the streaming mode feeds it one day at a time and keeps nothing else.

```mermaid
flowchart TD
    A["Read one day from PostgreSQL"] --> B["Add its readings to the current and next group"]
    B --> C["Next group full? Keep one point from the current group and forget the rest"]
    C --> D{"More days?"}
    D -->|"yes"| A
    D -->|"no"| E["1,000 points, ready to draw"]
```

The number of points isn't known before the end, so the groups are equal parts of the time range instead of equal counts. The picked points can differ a little from the LTTB mode's. A group without readings is skipped.

### 4. Store the day as plain bytes

To send an array, PostgreSQL converts its 17,280 values one by one. That was most of the database time that was left. A block of bytes is sent as it is.

```mermaid
flowchart LR
    a["<b>readings_daily</b><br/>41.23, 41.57,<br/>NULL, 42.10, ..."]
    b["<b>readings_packed</b><br/>4123, 4157,<br/>-32768, 4210, ..."]
    a -->|"× 100, rounded,<br/>2 bytes each"| b
```

The API divides by 100 again when it reads them. `-32768` marks a missing reading.

This has a price: SQL can't easily calculate with these values any more, and they are rounded. CPU and memory keep two decimals, response time keeps one.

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

The defaults are 7 days, 50 servers, one reading every 5 seconds, ending before 2026-12-01 (UTC). To replace data that is already there, add `-reset`, which drops only this project's tables, including the copies made by `-layouts`.

```sh
go run ./cmd/generate -reset -days 2 -servers 5 -interval 30s -seed 7 -end 2026-12-01
```

Set `DATABASE_URL` to use another database. The default is `postgres://fast_metrics:fast_metrics@localhost:5432/fast_metrics?sslmode=disable`.

The same seed and flags always give the same data.

If your data was generated before the packed table existed, this adds it and leaves the other tables alone:

```sh
go run ./cmd/generate -pack
```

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
curl 'http://127.0.0.1:8080/api/metrics?server=1&metric=cpu&from=2026-11-24T00:00:00Z&to=2026-12-01T00:00:00Z&mode=packed'
```

| Parameter | Values |
|---|---|
| `server` | A server number from `/api/info` |
| `metric` | `cpu`, `memory` or `response_ms` |
| `from`, `to` | RFC 3339 times; `from` is included, `to` is not. Write a `+` offset as `%2B` |
| `mode` | `raw` (one row per reading), `daily` (one row per day), `lttb` (daily, cut to at most 1000 points), `stream` (the same, while reading) or `packed` (streaming from packed bytes). For the [layout comparison](#what-about-partitioning-or-timescaledb): `raw_lttb`, `by_day`, `by_server` or `timescale` |

`/api/info` also gives the `storage` in bytes of each table that is built.

The reply holds `times` (unix seconds) and `values` side by side, with missing readings left out, and `stats`: query and processing time, rows and points read, and points sent.

## The page

The page is plain HTML, CSS and JavaScript in [web/](web/), built into the binary, so there is no build step for it. Charts are drawn with [uPlot](https://github.com/leeoniya/uPlot) 1.6.32, copied into [web/vendor/uplot/](web/vendor/uplot/) with its licence. It loads nothing from other sites. After changing a file in `web/`, restart the API.

Pick a server, a metric and a range, then switch between the modes, or press **Compare all**. The selection is kept in the URL.

If the [extra tables](#what-about-partitioning-or-timescaledb) are built, the page also has TimescaleDB as a sixth mode, and a **Compare tables** button that times the partitioned tables and shows their storage.

**Compare all** runs the modes one at a time: one unmeasured warm-up each, then 5 rounds with a different mode first each time. For each mode it shows the run with the median total.

The timings are measured in your browser, from the start of the request until the chart is on screen:

| Part | What it is |
|---|---|
| Database | Query, receive and decode, as reported by the API |
| LTTB | Cutting the points down, as reported by the API. The streaming and packed modes do this while reading, so it is shown together with the database time |
| Server, download and parsing | The rest of the request, plus reading the JSON |
| Drawing | Preparing the data and the chart until it is painted, including the wait for the next screen frame |

A load is not timed if the tab is hidden, because a hidden tab does not paint.

The memory bars at the bottom, and the memory number under the 30-day chart, are not live. They are the 10-user results from [above](#results), because Go keeps memory from earlier loads and a live number would mix the modes up. If you measure again, update `MEMORY_MB` in [web/app.js](web/app.js).

**Gaps.** The API leaves missing readings out. In the raw and daily modes the line breaks where two points are more than 1.5 intervals apart. LTTB points are unevenly spaced, so a long distance between two of them does not prove a gap: in the LTTB, streaming and packed modes no breaks are added, and a missing stretch is drawn as a straight line.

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
| `-modes` | the five main modes | Modes to measure, comma separated |

It sends one request at a time over a reused connection, without compression, and rotates which mode goes first. Once per server and range it checks that raw and daily return the same points. Any failed request stops it.

**Measured:** the time from just before a request is sent until the whole reply has been read, and the database time the API reports. The medians and 95th percentiles (nearest rank) are over the runs of all measured servers.

**Not measured:** reading the JSON and drawing the chart; the page measures those. Warm-ups and repeat runs benefit from caching, so this is not the time of a first load from disk.

### Memory and CPU

```sh
go run ./cmd/resources -container pgsql > resources.md
```

This one starts its own API, a fresh process for each mode and number of users, so don't start one for it. It reads `/proc`, so it runs on Linux only.

| Flag | Default | Meaning |
|---|---|---|
| `-users` | `1,10` | Users sending requests at the same time |
| `-days` | `30` | Ranges, each ending where the data ends |
| `-modes` | the five main modes | Modes to measure, comma separated. Add `timescale` if its table is built |
| `-requests` | 100 | Measured requests per case, shared by the users |
| `-container` | none | PostgreSQL's container, to measure its CPU time too |
| `-container-tool` | `podman` | Use `docker` for Docker |

If raw mode fails with 10 users, PostgreSQL has probably run out of shared memory. Turn its parallel workers off for all modes:

```sh
DATABASE_URL='postgres://fast_metrics:fast_metrics@localhost:5432/fast_metrics?sslmode=disable&max_parallel_workers_per_gather=0' \
  go run ./cmd/resources -container pgsql
```

PostgreSQL's own memory is not reported: its cache is shared by all modes, so a number per mode would mislead.

## Tables

| Table | What it holds |
|---|---|
| `servers` | One row per server |
| `readings` | One row per server per timestamp, stored in the order it would arrive |
| `readings_daily` | One row per server per day, one array per metric; a missing reading is NULL |
| `readings_packed` | The same days as blocks of 2-byte numbers; a missing reading is -32768 |
| `dataset` | One row describing what was generated |
| `readings_by_day`, `readings_by_server`, `readings_timescale` | Optional copies of `readings` in other layouts, made by `-layouts` |

## Tests

```sh
go test ./...
node --test    # the page's pure functions; needs Node 24, no packages
```

The database tests use their own temporary schema and are skipped if the database can't be reached.

## Licence

[MIT](LICENSE)
