package cmd

import (
	"database/sql"
	"time"

	flag "github.com/spf13/pflag"
	gormio "gorm.io/gorm"
)

// Config is the DB connection pool configuration. Build it with Default or bind
// it with AddFlags: the zero value is dangerous, because a zero MaxOpenConns
// means an unlimited pool.
type Config struct {
	// Maximum idle connections in the connection pool
	MaxIdleConns int
	// Maximum open connections in the connection pool
	MaxOpenConns int
	// Maximum amount of time a connection may be reused
	ConnMaxLifetime time.Duration
	// Maximum amount of time a connection may be idle
	ConnMaxIdleTime time.Duration
	// If true, select all model fields are selected by their names
	// https://gorm.io/docs/advanced_query.html#Smart-Select-Fields
	QueryFields bool
}

const (
	defaultMaxIdleConns    = 2
	defaultMaxOpenConns    = 50
	defaultConnMaxLifetime = 2 * time.Hour
	defaultConnMaxIdleTime = 30 * time.Minute

	// defaultQueryFields tells GORM to select all model fields by their names.
	// It is the value both AddFlags defaults to and Default returns, so the two
	// cannot drift apart.
	defaultQueryFields = true
)

// Default returns the documented pool configuration: 2 idle connections, 50
// open connections, a 2 hour reuse lifetime, a 30 minute idle timeout, and
// GORM selecting model fields by name. Callers that do not expose flags must
// still not start from the zero Config, whose MaxOpenConns of 0 means
// unlimited connections.
func Default() Config {
	return Config{
		MaxIdleConns:    defaultMaxIdleConns,
		MaxOpenConns:    defaultMaxOpenConns,
		ConnMaxLifetime: defaultConnMaxLifetime,
		ConnMaxIdleTime: defaultConnMaxIdleTime,
		QueryFields:     defaultQueryFields,
	}
}

// Add service authentication flags to the given flagset.
func (cfg *Config) AddFlags(f *flag.FlagSet) {
	f.IntVar(&cfg.MaxIdleConns, "db-max-idle-conns", defaultMaxIdleConns, "Sets the maximum number of DB connections in the idle connection pool")
	f.IntVar(&cfg.MaxOpenConns, "db-max-open-conns", defaultMaxOpenConns, "Sets the maximum number of open connections to the database")
	f.DurationVar(&cfg.ConnMaxLifetime, "db-conn-max-lifetime", defaultConnMaxLifetime, "Sets the maximum amount of time a DB connection may be reused")
	f.DurationVar(&cfg.ConnMaxIdleTime, "db-conn-max-idle-time", defaultConnMaxIdleTime, "Sets the maximum amount of time a DB connection may be idle")
	f.BoolVar(&cfg.QueryFields, "db-query-fields", defaultQueryFields, "Tells GORM to select all fields by their names")
}

// Apply the configuration to the given DB.
func (cfg *Config) ApplyTo(db *sql.DB, gormConfig *gormio.Config) {
	db.SetMaxIdleConns(cfg.MaxIdleConns)
	db.SetMaxOpenConns(cfg.MaxOpenConns)
	db.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	db.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)
	gormConfig.QueryFields = cfg.QueryFields
}
