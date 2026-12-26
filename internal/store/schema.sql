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

-- The same readings as readings_daily, but each element is a big-endian int16
-- at byte 2*i: round(reading * scale), where scale is 100 for cpu and memory and
-- 10 for response_ms. A missing reading is -32768. EXTERNAL stores the bytes
-- uncompressed, as they barely compress.
CREATE TABLE IF NOT EXISTS readings_packed (
    server_id   int   NOT NULL,
    day         date  NOT NULL,
    cpu         bytea STORAGE EXTERNAL NOT NULL,
    memory      bytea STORAGE EXTERNAL NOT NULL,
    response_ms bytea STORAGE EXTERNAL NOT NULL,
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
