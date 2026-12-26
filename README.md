# fast-metrics-demo

This isn't a Grafana replacement. It's a small case study of what makes dashboards slow and how to fix it.

It uses generated server-monitoring data (CPU, memory, response time) in plain PostgreSQL. The plan is in [docs/plan.md](docs/plan.md) and the decisions are in [docs/decisions.md](docs/decisions.md).

So far only step 1 exists: the database tables, a data generator, and the daily array table.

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

The database test uses its own temporary schema and is skipped if the database can't be reached.

## Licence

[MIT](LICENSE)
