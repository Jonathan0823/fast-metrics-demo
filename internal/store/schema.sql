-- All days are UTC. The readings primary key is added after the bulk load.
CREATE TABLE IF NOT EXISTS servers (
    id   int PRIMARY KEY,
    name text NOT NULL
);

CREATE TABLE IF NOT EXISTS readings (
    recorded_at timestamptz NOT NULL,
    server_id   int         NOT NULL,
    cpu         real        NOT NULL,
    memory      real        NOT NULL,
    response_ms real        NOT NULL
);

-- Array element i (0-based) is the reading at day 00:00 UTC + i * interval.
-- A missing reading is a NULL element.
CREATE TABLE IF NOT EXISTS readings_daily (
    server_id   int    NOT NULL,
    day         date   NOT NULL,
    cpu         real[] NOT NULL,
    memory      real[] NOT NULL,
    response_ms real[] NOT NULL,
    PRIMARY KEY (server_id, day)
);

-- One row describing what was generated. end_at is exclusive.
CREATE TABLE IF NOT EXISTS dataset (
    interval_seconds int         NOT NULL,
    start_at         timestamptz NOT NULL,
    end_at           timestamptz NOT NULL,
    servers          int         NOT NULL,
    seed             bigint      NOT NULL
);
