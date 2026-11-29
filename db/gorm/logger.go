package gorm

import (
	"context"
	"errors"
	"time"

	"github.com/duongcongtoai/keyloop/tracing"
	"github.com/rs/zerolog"
	"gorm.io/gorm"
	glogger "gorm.io/gorm/logger"
)

type loggerOption func(*gormZerolog)

// Enable showing logs for RecordNotFound errors.
func WithShowRecordNotFound() loggerOption {
	return func(gz *gormZerolog) {
		gz.showRecordNotFound = true
	}
}

// Set the threshold for slow query messages.
func WithSlowThreshold(t time.Duration) loggerOption {
	return func(gz *gormZerolog) {
		gz.slowThreshold = t
	}
}

// Construct a new gorm logger using the given zerolog logger
func NewLogger(log zerolog.Logger, options ...loggerOption) glogger.Interface {
	gz := gormZerolog{
		log:           log,
		slowThreshold: time.Millisecond * 200,
	}
	for _, opt := range options {
		opt(&gz)
	}
	return gz
}

// Implements a gorm logger using zerolog
type gormZerolog struct {
	log                zerolog.Logger
	showRecordNotFound bool
	slowThreshold      time.Duration
}

// Create logger with given level
func (gz gormZerolog) LogMode(level glogger.LogLevel) glogger.Interface {
	switch level {
	case glogger.Silent:
		gz.log = gz.log.Level(zerolog.Disabled)
	case glogger.Error:
		gz.log = gz.log.Level(zerolog.ErrorLevel)
	case glogger.Warn:
		gz.log = gz.log.Level(zerolog.WarnLevel)
	case glogger.Info:
		gz.log = gz.log.Level(zerolog.InfoLevel)
	}
	return gz
}

// Write log at INFO level
func (gz gormZerolog) Info(ctx context.Context, msg string, args ...interface{}) {
	gz.log.Info().Str("func", "gormZerolog.Info").Msgf(msg, args...)
}

// Write log at WARN level
func (gz gormZerolog) Warn(ctx context.Context, msg string, args ...interface{}) {
	gz.log.Warn().Str("func", "gormZerolog.Warn").Msgf(msg, args...)
}

// Write log at ERROR level
func (gz gormZerolog) Error(ctx context.Context, msg string, args ...interface{}) {
	gz.log.Error().Str("func", "gormZerolog.Error").Msgf(msg, args...)
}

// Write trace log
func (gz gormZerolog) Trace(ctx context.Context, begin time.Time, fc func() (sql string, rowsAffected int64), err error) {
	if gz.log.GetLevel() > zerolog.ErrorLevel {
		// Logs disabled
		return
	}
	if errors.Is(err, gorm.ErrRecordNotFound) && !gz.showRecordNotFound {
		// Ignore
		return
	}
	log := tracing.WithTrace(ctx, gz.log)
	var evt *zerolog.Event
	if err != nil {
		evt = log.Debug().Str("func", "gormZerolog.Trace")
	} else {
		evt = log.Trace().Str("func", "gormZerolog.Trace")
	}
	elapsed := time.Since(begin)
	evt = evt.Dur("elapsed", elapsed)
	sql, rows := fc()
	if sql != "" {
		evt = evt.Str("sql", sql)
	}
	if rows >= 0 {
		evt = evt.Int64("rows", rows)
	}
	if err != nil {
		evt = evt.Err(err)
	}
	if elapsed > gz.slowThreshold {
		evt.Msg("Slow Query!")
	} else {
		evt.Send()
	}
}
