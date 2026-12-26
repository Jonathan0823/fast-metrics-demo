# fast-metrics-demo

This isn't a Grafana replacement. It's a small case study of what makes dashboards slow and how to fix it.

It uses generated server-monitoring data (CPU, memory, response time) in plain PostgreSQL. The plan is in [docs/plan.md](docs/plan.md) and the decisions are in [docs/decisions.md](docs/decisions.md).

So far steps 1 to 3 exist: the database tables, a data generator, the daily array table, an HTTP API and a page with a chart.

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
