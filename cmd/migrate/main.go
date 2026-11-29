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

	"github.com/duongcongtoai/helper/db/migrate"
)

// main runs the requested Goose command against the database named by -dsn, or by
// DATABASE_URL when the flag is absent.
func main() {
	dsn := flag.String("dsn", os.Getenv("DATABASE_URL"), "Postgres DSN (defaults to $DATABASE_URL)")
	command := flag.String("cmd", "up", "up, down, status, or version")
	steps := flag.Int("steps", 1, "number of migrations to roll back")
	timeout := flag.Duration("timeout", 60*time.Second, "operation timeout")
	flag.Parse()

	// There is no built-in DSN: the Makefile owns the development default, so an
	// empty value here is a mistake rather than a request for the dev database.
	if *dsn == "" {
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
		err = migrate.Up(ctx, db)
	case "down":
		err = migrate.Down(ctx, db, *steps)
	case "status":
		err = migrate.Status(ctx, db)
	case "version":
		err = migrate.Version(ctx, db)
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
