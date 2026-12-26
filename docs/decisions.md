# Decisions

| Decision | Choice | Why | Tradeoff |
|---|---|---|---|
| Database | Plain PostgreSQL 17, in a Podman container | Common, and enough for this case study | Specialised time-series databases may be faster |
| API | Go with Gin and pgx | Browsers can't query PostgreSQL directly, and LTTB needs somewhere to run | One more process than a static page |
| Data size | 50 servers, every 5 seconds, 7 days for testing and 90 for results | Large enough to show the problem, still fits on a laptop | Smaller than many production datasets |
| Daily table | One row per server per day, one array per metric | Far fewer rows to find and read | Changing one reading rewrites a whole array |
| Timestamps | Worked out from array position | No need to store them | Needs a fixed interval; gaps must be NULL |
| Raw table | Index on (server_id, recorded_at), rows stored in arrival order | A fair slow version | Larger on disk |
