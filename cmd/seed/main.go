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
	"github.com/duongcongtoai/keyloop/log"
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

// run performs the whole seeding against the database named by DATABASE_URL, and
// fails when that variable is unset.
func run(ctx context.Context) error {
	logger := log.NewLogger("info")

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL is required")
	}

	gormDB, err := gormio.Open(postgres.Open(dsn), &gormio.Config{
		Logger: dbprovider.NewLogger(logger),
	})
	if err != nil {
		return fmt.Errorf("connect to database: %w", err)
	}

	sqlDB, err := gormDB.DB()
	if err != nil {
		return fmt.Errorf("retrieve underlying sql.DB: %w", err)
	}

	// Seeding must work on a fresh database, so migrations come first.
	if err := migrate.Up(ctx, sqlDB); err != nil {
		return err
	}

	provider := dbprovider.New(gormDB)
	if err := seed.SeedData(ctx, &provider); err != nil {
		return fmt.Errorf("seed database: %w", err)
	}

	logger.Info().Str("func", "run").Msg("seeded database")
	return nil
}
