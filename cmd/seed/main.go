// Command seed applies the repository's migrations and writes the development
// seed data. It is the only way the master data is created: the API server never
// seeds on boot.
//
// The Postgres DSN comes from DATABASE_URL and defaults to the development
// database started by `make db-up`.
package main

import (
	"context"
	"fmt"
	"os"

	dbprovider "github.com/duongcongtoai/helper/db/gorm"
	"github.com/duongcongtoai/helper/db/migrate"
	"github.com/duongcongtoai/helper/internal/seed"
	"github.com/duongcongtoai/helper/log"
	"gorm.io/driver/postgres"
	gormio "gorm.io/gorm"
)

// defaultDSN is the development database started by `make db-up`.
const defaultDSN = "postgres://postgres:postgres@localhost:55432/keyloop?sslmode=disable"

// main connects to the database, applies every pending migration, seeds the
// master data, and reports the outcome on stderr with a non-zero exit code.
func main() {
	if err := run(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "seed: %v\n", err)
		os.Exit(1)
	}
}

// run performs the whole seeding against the database named by DATABASE_URL.
func run(ctx context.Context) error {
	logger := log.NewLogger("info")

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = defaultDSN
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

	logger.Info().Msg("seeded database")
	return nil
}
