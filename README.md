# fast-metrics-demo

This isn't a Grafana replacement. It's a small case study of what makes dashboards slow and how to fix it.

It uses generated server-monitoring data (CPU, memory, response time) in plain PostgreSQL. The plan is in [docs/plan.md](docs/plan.md) and the decisions are in [docs/decisions.md](docs/decisions.md).

So far steps 1 and 2 exist: the database tables, a data generator, the daily array table, and an HTTP API.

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

## Run the API

```sh
go run ./cmd/api
```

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
```

The database tests use their own temporary schema and are skipped if the database can't be reached.

## Licence

[MIT](LICENSE)
