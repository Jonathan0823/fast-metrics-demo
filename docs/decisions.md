# Decisions

| Decision | Choice | Why | Tradeoff |
|---|---|---|---|
| Database | Plain PostgreSQL 17, in a Podman container | Common, and enough for this case study | TimescaleDB reads raw rows faster and stores them smaller, but was slower than the daily tables here |
| API | Go with Gin and pgx | Browsers can't query PostgreSQL directly, and LTTB needs somewhere to run | One more process than a static page |
| Data size | 50 servers, every 5 seconds, 7 days for testing and 30 for results | Large enough to show the problem, still fits on a laptop | Smaller than many production datasets |
| Daily table | One row per server per day, one array per metric | Far fewer rows to find and read | Changing one reading rewrites a whole array |
| Timestamps | Worked out from array position | No need to store them | Needs a fixed interval; gaps must be NULL |
| Query plans | Planned for the real dates every time (`plan_cache_mode=force_custom_plan`) | A reused plan made the 30-day raw query about twice as slow, which would make the comparison unfair | A little planning time per query |
| Raw table | Index on (server_id, recorded_at), rows stored in arrival order | A fair slow version | Larger on disk |
| Streaming LTTB | Groups are equal parts of the time range | The number of points isn't known until the end | Picked points can differ a little from normal LTTB |
| Packed table | 2-byte whole numbers in a `bytea`, uncompressed | PostgreSQL sends it without converting each value, and it takes half the space | Hard to use in SQL, and values are rounded to 0.01 (response time to 0.1) |
