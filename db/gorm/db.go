package gorm

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	backoff "github.com/cenkalti/backoff/v5"
	"github.com/duongcongtoai/keyloop/db/cmd"
	"github.com/duongcongtoai/keyloop/db/metrics"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/rs/zerolog"
	"gorm.io/driver/postgres"
	gormio "gorm.io/gorm"
)

var (
	// Allow mocking for tests
	gormOpen     = gormio.Open
	postgresOpen func(dsn string) gormio.Dialector
)

// Basic gorm database provider.
type Provider interface {
	// Gets the Gorm DB, possible transaction from context
	GetDB(ctx context.Context) *gormio.DB

	// Perform the given handler in a DB transaction
	Transaction(ctx context.Context, handler func(context.Context) error) error
}

// Instantiate a new gorm database provider
func New(db *gormio.DB) GormDB {
	// Return provider
	return GormDB{
		rwDB: db,
	}
}

// Implementation of a gorm database provider
type GormDB struct {
	rwDB *gormio.DB
	roDB *gormio.DB
}

// Type used for transaction field in context.Context
type gormTransactionDB struct{}

// Key used for transaction field in context.Context
var dbTransactionKey gormTransactionDB

// GetDB gets the Gorm DB, possible transaction from context
func (p *GormDB) GetDB(ctx context.Context) *gormio.DB {
	if db, ok := ctx.Value(dbTransactionKey).(*gormio.DB); ok {
		return db.WithContext(ctx)
	}
	if p.rwDB != nil && p.rwDB.Statement != nil {
		return p.rwDB.WithContext(ctx)
	}
	return p.rwDB
}

// GetReadOnlyDB gets the Gorm read-only DB.
// If there is an ongoing transaction in the given context, the read-write DB used in the transaction is always returned.
// Otherwise the read-only DB is returned.
func (p *GormDB) GetReadOnlyDB(ctx context.Context) *gormio.DB {
	if db, ok := ctx.Value(dbTransactionKey).(*gormio.DB); ok {
		return db // Do not set WithContext, since we're already in a transaction context.
	}
	if p.roDB != nil && p.roDB.Statement != nil {
		return p.roDB.WithContext(ctx)
	}
	return p.GetDB(ctx)
}

// HasTransaction returns true when the given context contains a transaction.
func HasTransaction(ctx context.Context) bool {
	_, ok := ctx.Value(dbTransactionKey).(*gormio.DB)
	return ok
}

// Transaction performs the given handler in a DB transaction
func (p *GormDB) Transaction(ctx context.Context, handler func(context.Context) error) error {
	return p.rwDB.WithContext(ctx).Transaction(func(tx *gormio.DB) error {
		ctx := context.WithValue(ctx, dbTransactionKey, tx)
		return handler(ctx)
	})
}

// OpenAndInitializeDB creates a new gorm database provider with configuration and metrics.
// It combines database opening, connection pool configuration, and metrics registration.
// At least a read-write DSN must be provided.
// If a read-only DSN is also provided, that will be opened as read-only database connection.
// If it is not desired to use a seperate read-only connection, pass an empty string to roDsn.
// logger is the shared zerolog logger every caught failure is reported through; the
// DSNs are never part of an event.
func OpenAndInitializeDB(ctx context.Context, rwDsn, roDsn string, gormConfig *gormio.Config, cfg *cmd.Config, logger zerolog.Logger) (GormDB, error) {
	log := logger.With().Str("func", "OpenAndInitializeDB").Logger()

	rwDsn = strings.TrimSpace(rwDsn)
	roDsn = strings.TrimSpace(roDsn)

	// If read-write dsn is empty, return an error
	if rwDsn == "" {
		return GormDB{}, fmt.Errorf("database url missing")
	}

	// Open gorm read-write database with retry
	rwDB, err := OpenDatabaseWithRetry(ctx, rwDsn, gormConfig, logger)
	if err != nil {
		log.Debug().Err(err).Msg("open database failed")
		return GormDB{}, err
	}

	// Get the underlying sql.DB with retry
	rwSqlDB, err := GetSQLDBWithRetry(ctx, rwDB, logger)
	if err != nil {
		log.Debug().Err(err).Msg("get sql.DB failed")
		return GormDB{}, err
	}

	// Apply connection pool configuration
	cfg.ApplyTo(rwSqlDB, gormConfig)

	// Register metrics collector
	collector := metrics.NewStatsCollector(rwSqlDB, metrics.SubsystemRW)
	if err := prometheus.Register(collector); err != nil {
		if _, ok := err.(prometheus.AlreadyRegisteredError); !ok {
			log.Debug().Err(err).Msg("register read-write metrics collector failed")
			return GormDB{}, fmt.Errorf("failed to register read-write metrics collector: %w", err)
		}
	}

	var roDB *gormio.DB
	if roDsn != "" {
		// Open gorm read-only database with retry (if dsn provided)
		roDB, err = OpenDatabaseWithRetry(ctx, roDsn, gormConfig, logger)
		if err != nil {
			log.Debug().Err(err).Msg("open database failed")
			return GormDB{}, err
		}

		// Get the underlying sql.DB with retry
		roSqlDB, err := GetSQLDBWithRetry(ctx, roDB, logger)
		if err != nil {
			log.Debug().Err(err).Msg("get sql.DB failed")
			return GormDB{}, err
		}

		// Apply connection pool configuration
		cfg.ApplyTo(roSqlDB, gormConfig)

		// Register metrics collector
		collector := metrics.NewStatsCollector(roSqlDB, metrics.SubsystemRO)
		if err := prometheus.Register(collector); err != nil {
			if _, ok := err.(prometheus.AlreadyRegisteredError); !ok {
				log.Debug().Err(err).Msg("register read-only metrics collector failed")
				return GormDB{}, fmt.Errorf("failed to register read-only metrics collector: %w", err)
			}
		}
	} else {
		// Use read-write also as read-only DB
		roDB = rwDB
	}

	// Create and return provider
	return GormDB{
		rwDB: rwDB,
		roDB: roDB,
	}, nil
}

// OpenDatabaseWithRetry opens a gorm database with a maximum of 5 retries and exponential backoff.
// logger is the shared zerolog logger: every failed attempt and the final failure are
// reported at Debug with the attempt number. The DSN is never logged.
func OpenDatabaseWithRetry(ctx context.Context, dsn string, gormConfig *gormio.Config, logger zerolog.Logger) (*gormio.DB, error) {
	log := logger.With().Str("func", "OpenDatabaseWithRetry").Logger()

	// If dsn is empty, return an error
	if strings.TrimSpace(dsn) == "" {
		return nil, fmt.Errorf("database url missing")
	}

	opener := postgres.Open
	if postgresOpen != nil { // for testing
		opener = postgresOpen
	}
	// Open gorm database with retry
	attempt := 0
	db, err := backoff.Retry(ctx, func() (*gormio.DB, error) {
		attempt++
		opened, err := gormOpen(opener(dsn), gormConfig)
		if err != nil {
			if strings.Contains(err.Error(), "cannot parse") {
				// The driver echoes the connection string in a parse error, and the
				// password lives in that string, so the cause is dropped rather than
				// logged or wrapped: docs/patterns.md §2 forbids logging a DSN.
				return nil, backoff.Permanent(errors.New("database url cannot be parsed"))
			}
			log.Debug().Int("attempt", attempt).Err(err).Msg("open database attempt failed")
			return nil, err
		}
		return opened, nil
	}, backoff.WithBackOff(backoff.NewExponentialBackOff()), backoff.WithMaxTries(5))
	if err != nil {
		log.Debug().Int("attempt", attempt).Err(err).Msg("open database failed")
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	return db, nil
}

// GetSQLDBWithRetry gets the underlying sql.DB with a maximum of 5 retries and exponential backoff.
// logger is the shared zerolog logger: every failed attempt and the final failure are
// reported at Debug with the attempt number.
func GetSQLDBWithRetry(ctx context.Context, db *gormio.DB, logger zerolog.Logger) (*sql.DB, error) {
	log := logger.With().Str("func", "GetSQLDBWithRetry").Logger()

	// Get the underlying sql.DB with retry
	attempt := 0
	sqlDB, err := backoff.Retry(ctx, func() (*sql.DB, error) {
		attempt++
		got, err := db.DB()
		if err != nil {
			log.Debug().Int("attempt", attempt).Err(err).Msg("get sql.DB attempt failed")
			return nil, err
		}
		return got, nil
	}, backoff.WithBackOff(backoff.NewExponentialBackOff()), backoff.WithMaxTries(5))
	if err != nil {
		log.Debug().Int("attempt", attempt).Err(err).Msg("get sql.DB failed")
		return nil, fmt.Errorf("failed to get sql.DB: %w", err)
	}

	return sqlDB, nil
}

// WithTestRegistry provides test isolation for Prometheus metrics.
// Use this in tests that register metrics to avoid conflicts between tests.
func WithTestRegistry(t *testing.T) func() {
	testRegistry := prometheus.NewRegistry()
	originalRegisterer := prometheus.DefaultRegisterer
	originalGatherer := prometheus.DefaultGatherer
	prometheus.DefaultRegisterer = testRegistry
	prometheus.DefaultGatherer = testRegistry
	return func() {
		prometheus.DefaultRegisterer = originalRegisterer
		prometheus.DefaultGatherer = originalGatherer
	}
}
