package test

import "os"

// GetDatabaseURL returns the database URL for integration tests. Set
// TEST_DATABASE_URL to point at a local Postgres; the default matches the
// docker-compose port used by the original helper.
func GetDatabaseURL() string {
	if value := os.Getenv("TEST_DATABASE_URL"); value != "" {
		return value
	}
	return "postgres://postgres:postgres@localhost:54321/postgres"
}
