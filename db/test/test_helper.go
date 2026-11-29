package test

import "os"

// GetDatabaseURL returns the database URL integration tests connect to. It reads
// DATABASE_URL only and returns it verbatim, so the result may be empty when the
// variable is unset: no default is built in here, because the Makefile owns the
// development default. Callers must fail clearly on an empty value rather than
// skip or dial an arbitrary database.
func GetDatabaseURL() string {
	return os.Getenv("DATABASE_URL")
}
