// Command migrate applies the repository's SQL migrations to Postgres.
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"os"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/duongcongtoai/keyloop/db/migrate"
	"github.com/duongcongtoai/keyloop/log"
)

// main runs the requested Goose command against the database named by -dsn, or by
// DATABASE_URL when the flag is absent, and names whichever input is missing when
// neither supplies a DSN.
func main() {
	dsn := flag.String("dsn", os.Getenv("DATABASE_URL"), "Postgres DSN (defaults to $DATABASE_URL)")
	command := flag.String("cmd", "up", "up, down, status, or version")
	steps := flag.Int("steps", 1, "number of migrations to roll back")
	timeout := flag.Duration("timeout", 60*time.Second, "operation timeout")
	flag.Parse()

	// LOG_LEVEL decides the verbosity of the migration failures the db/migrate
	// helpers log as they catch them; an unset value means info, as in cmd/server.
	logLevel := os.Getenv("LOG_LEVEL")
	if logLevel == "" {
		logLevel = "info"
	}
	logger := log.NewLogger(logLevel)

	// dsnSet records whether -dsn appeared at all: flag.Visit reports only the flags
	// the operator set, and the flag's own default is $DATABASE_URL, so an empty
	// value with -dsn present came from the flag rather than from the environment.
	dsnSet := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "dsn" {
			dsnSet = true
		}
	})

	// There is no built-in DSN: the Makefile owns the development default, so an
	// empty value here is a mistake rather than a request for the dev database. The
	// message names whichever input was empty, because telling someone "DATABASE_URL
	// is not set" after they passed -dsn '' points them at the wrong knob.
	if *dsn == "" {
		if dsnSet {
			fail("-dsn must not be empty: pass a DSN, or drop the flag to use $DATABASE_URL")
		}
		fail("DATABASE_URL is not set: export it or pass -dsn")
	}

	db, err := sql.Open("pgx", *dsn)
	if err != nil {
		fail("open database: %v", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		fail("connect to database: %v", err)
	}

	switch *command {
	case "up":
		err = migrate.Up(ctx, db, logger)
	case "down":
		err = migrate.Down(ctx, db, *steps, logger)
	case "status":
		err = migrate.Status(ctx, db, logger)
	case "version":
		err = migrate.Version(ctx, db, logger)
	default:
		fail("unknown command %q: use up, down, status, or version", *command)
	}
	if err != nil {
		fail("%v", err)
	}
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "migrate: "+format+"\n", args...)
	os.Exit(1)
}
