// Command seed applies the repository's migrations and writes the development
// seed data. It is the only way the master data is created: the API server never
// seeds on boot.
//
// The Postgres DSN must come from DATABASE_URL; there is no default in the
// binary. `make seed` exports the development value, and any other invocation has
// to name the database itself.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	dbprovider "github.com/duongcongtoai/keyloop/db/gorm"
	"github.com/duongcongtoai/keyloop/db/migrate"
	"github.com/duongcongtoai/keyloop/internal/seed"
	logpkg "github.com/duongcongtoai/keyloop/log"
	"gorm.io/driver/postgres"
	gormio "gorm.io/gorm"
)

// main connects to the database, applies every pending migration, seeds the
// master data, and reports the outcome on stderr with a non-zero exit code.
func main() {
	if err := run(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "seed: %v\n", err)
		os.Exit(1)
	}
}

// logLevel returns the zerolog level name from LOG_LEVEL, defaulting to info, the
// way cmd/server reads it.
func logLevel() string {
	level := os.Getenv("LOG_LEVEL")
	if level == "" {
		level = "info"
	}
	return level
}

// run performs the whole seeding against the database named by DATABASE_URL, and
// fails when that variable is unset.
func run(ctx context.Context) error {
	logger := logpkg.NewLogger(logLevel())
	// The scoped object is named log, as docs/patterns.md §2 calls it, which is why
	// the package import is aliased to logpkg: an unaliased import would be shadowed
	// for the rest of this function.
	log := logger.With().Str("func", "run").Logger()

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL is required")
	}

	gormDB, err := gormio.Open(postgres.Open(dsn), &gormio.Config{
		Logger: dbprovider.NewLogger(logger),
	})
	if err != nil {
		// Opening only parses the DSN, and the driver echoes the connection
		// string in a parse error; the password lives there, so the cause is
		// dropped rather than logged or returned: docs/patterns.md §2 forbids
		// logging a DSN.
		log.Debug().Msg("open database failed")
		return errors.New("connect to database: database url cannot be parsed")
	}

	sqlDB, err := gormDB.DB()
	if err != nil {
		log.Debug().Err(err).Msg("retrieve underlying sql.DB failed")
		return fmt.Errorf("retrieve underlying sql.DB: %w", err)
	}

	// Seeding must work on a fresh database, so migrations come first.
	if err := migrate.Up(ctx, sqlDB, logger); err != nil {
		return err
	}

	provider := dbprovider.New(gormDB)
	if err := seed.SeedData(ctx, &provider, logger); err != nil {
		log.Debug().Err(err).Msg("seed database failed")
		return fmt.Errorf("seed database: %w", err)
	}

	log.Info().Msg("seeded database")
	return nil
}
