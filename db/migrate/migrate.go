// Package migrate applies the embedded SQL migrations with Goose.
package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/pressly/goose/v3"
	"github.com/rs/zerolog"

	"github.com/duongcongtoai/keyloop/migrations"
)

// prepare points Goose at the embedded migrations and the postgres dialect.
// logger is the shared zerolog logger the dialect failure is reported through.
func prepare(logger zerolog.Logger) error {
	log := logger.With().Str("func", "migrate.prepare").Logger()

	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		log.Debug().Err(err).Msg("set goose dialect failed")
		return fmt.Errorf("set goose dialect: %w", err)
	}
	return nil
}

// Up applies every pending migration.
// logger is the shared zerolog logger every caught failure is reported through.
func Up(ctx context.Context, db *sql.DB, logger zerolog.Logger) error {
	log := logger.With().Str("func", "migrate.Up").Logger()

	if err := prepare(logger); err != nil {
		log.Debug().Err(err).Msg("prepare migrations failed")
		return err
	}
	if err := goose.UpContext(ctx, db, "."); err != nil {
		log.Debug().Err(err).Msg("migrate up failed")
		return fmt.Errorf("migrate up: %w", err)
	}
	return nil
}

// Down rolls back steps migrations, newest first.
// logger is the shared zerolog logger every caught failure is reported through.
func Down(ctx context.Context, db *sql.DB, steps int, logger zerolog.Logger) error {
	log := logger.With().Str("func", "migrate.Down").Logger()

	if steps < 1 {
		return errors.New("steps must be positive")
	}
	if err := prepare(logger); err != nil {
		log.Debug().Err(err).Msg("prepare migrations failed")
		return err
	}
	for i := 0; i < steps; i++ {
		if err := goose.DownContext(ctx, db, "."); err != nil {
			log.Debug().Int("step", i+1).Err(err).Msg("migrate down failed")
			return fmt.Errorf("migrate down step %d: %w", i+1, err)
		}
	}
	return nil
}

// Status prints the applied and pending migrations.
// logger is the shared zerolog logger every caught failure is reported through.
func Status(ctx context.Context, db *sql.DB, logger zerolog.Logger) error {
	log := logger.With().Str("func", "migrate.Status").Logger()

	if err := prepare(logger); err != nil {
		log.Debug().Err(err).Msg("prepare migrations failed")
		return err
	}
	if err := goose.StatusContext(ctx, db, "."); err != nil {
		log.Debug().Err(err).Msg("migrate status failed")
		return fmt.Errorf("migrate status: %w", err)
	}
	return nil
}

// Version prints the current migration version.
// logger is the shared zerolog logger every caught failure is reported through.
func Version(ctx context.Context, db *sql.DB, logger zerolog.Logger) error {
	log := logger.With().Str("func", "migrate.Version").Logger()

	if err := prepare(logger); err != nil {
		log.Debug().Err(err).Msg("prepare migrations failed")
		return err
	}
	if err := goose.VersionContext(ctx, db, "."); err != nil {
		log.Debug().Err(err).Msg("migrate version failed")
		return fmt.Errorf("migrate version: %w", err)
	}
	return nil
}
