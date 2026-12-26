package store

import "os"

const defaultURL = "postgres://fast_metrics:fast_metrics@localhost:5432/fast_metrics?sslmode=disable"

// URL returns the database to use: DATABASE_URL, or the local default.
func URL() string {
	if url := os.Getenv("DATABASE_URL"); url != "" {
		return url
	}
	return defaultURL
}
