package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	dbcmd "github.com/duongcongtoai/keyloop/db/cmd"
	dbprovider "github.com/duongcongtoai/keyloop/db/gorm"
	"github.com/duongcongtoai/keyloop/db/migrate"
	"github.com/duongcongtoai/keyloop/internal/scheduler"
	"github.com/duongcongtoai/keyloop/internal/scheduler/model"
	"github.com/duongcongtoai/keyloop/internal/scheduler/service"
	logpkg "github.com/duongcongtoai/keyloop/log"
	"github.com/duongcongtoai/keyloop/tracing"
	"github.com/rs/zerolog"
	gormio "gorm.io/gorm"
)

// main starts the Unified Service Scheduler HTTP server and exits non-zero when
// run reports a failure.
//
// This is the only place in the process that calls os.Exit, and it is reached
// after every defer in run has finished. zerolog's Fatal level exits through
// os.Exit itself, which skips deferred functions, so a startup failure would
// lose the span batch the tracing exporter still holds. run returns errors
// instead, which is why nothing below may call Fatal.
func main() {
	if err := run(); err != nil {
		os.Exit(1)
	}
}

// run wires the process and blocks until the HTTP server stops, a startup step
// fails, or ListenAndServe reports a failure. Every defer registered here runs
// before the error reaches main, so the tracing flush covers every path.
func run() error {
	databaseURL := os.Getenv("DATABASE_URL")

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	logLevel := os.Getenv("LOG_LEVEL")
	if logLevel == "" {
		logLevel = "info"
	}

	logger := logpkg.NewLogger(logLevel)
	// Two objects, on purpose (docs/patterns.md §2): logger stays bare because it is
	// handed to the GORM adapter, the store, the booking service, the migration
	// helper, and the HTTP mux, each of which initialises its own func field; log is
	// run's scoped object so its own events carry func exactly once.
	log := logger.With().Str("func", "run").Logger()

	// There is no built-in DSN: the Makefile and docker-compose own the defaults,
	// so an unset DATABASE_URL is a mistake the operator has to hear about.
	if databaseURL == "" {
		log.Error().Msg("DATABASE_URL is required: export it or run through the Makefile")
		return errors.New("DATABASE_URL is required")
	}

	ctx := context.Background()

	// Tracing is installed before the router is built. That order is a deliberate
	// convention, not a technical mandate: otelhttp holds the delegating global
	// propagator and resolves the tracer provider per request, so a mux built
	// earlier would still extract an inbound trace context once Setup runs. The
	// rule is kept because it is checkable at a glance, that nothing in this
	// process builds a handler before the provider is installed. A failure here
	// is logged and ignored on purpose: Setup has already left the process
	// defaults in place, so the service runs untraced, which is a supported
	// state. Tracing must never be a reason the service refuses to boot.
	traceShutdown, err := tracing.Setup(ctx, logger)
	if err != nil {
		log.Error().Err(err).Msg("tracing setup failed, continuing without spans")
	}

	// Deferred here, at the point the provider is installed, so it also covers an
	// early return added anywhere below. Defers run in reverse order, so this one
	// still runs last: after server.Shutdown further down has drained the
	// in-flight requests, which is the batch that must be complete.
	//
	// Because run returns errors instead of calling Fatal, no path out of this
	// function can skip the flush: a startup failure exports the spans it created
	// before main exits.
	defer shutdownTracing(traceShutdown, logger)

	log.Info().Str("dsn", redactDSN(databaseURL)).Msg("connecting to database")
	// OpenAndInitializeDB applies the pool configuration and registers the
	// database/sql connection-pool collector, so the exported metrics include
	// go_db_stats_connections_* from the first scrape.
	cfg := dbcmd.Default()
	gormConfig := &gormio.Config{Logger: dbprovider.NewLogger(logger)}
	provider, err := dbprovider.OpenAndInitializeDB(ctx, databaseURL, "", gormConfig, &cfg, logger)
	if err != nil {
		log.Error().Err(err).Msg("failed to connect to database")
		return fmt.Errorf("connect to database: %w", err)
	}

	sqlDB, err := provider.GetDB(context.Background()).DB()
	if err != nil {
		log.Error().Err(err).Msg("failed to retrieve underlying sql.DB")
		return fmt.Errorf("retrieve underlying sql.DB: %w", err)
	}

	log.Info().Msg("running database migrations")
	if err := migrate.Up(ctx, sqlDB, logger); err != nil {
		log.Error().Err(err).Msg("failed to apply database migrations")
		return fmt.Errorf("apply database migrations: %w", err)
	}

	store := model.NewGormStore(&provider, logger)
	svc := service.NewBooking(store, logger)

	mux := scheduler.NewMux(svc, logger)

	server := &http.Server{
		Addr:         ":" + port,
		Handler:      mux,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	shutdownChan := make(chan os.Signal, 1)
	signal.Notify(shutdownChan, os.Interrupt, syscall.SIGTERM)

	// Capacity 1 so the goroutine can hand the failure over and finish even when
	// run has already returned through the signal branch: nothing may block on a
	// send to a channel nobody reads.
	serveErr := make(chan error, 1)
	go func() {
		if err := startServer(logger, server, port); err != nil {
			serveErr <- err
		}
	}()

	select {
	case err := <-serveErr:
		// startServer already logged and wrapped it; run is the layer that stops.
		log.Error().Err(err).Msg("HTTP server failed")
		return err
	case sig := <-shutdownChan:
		log.Info().Str("signal", sig.String()).Msg("shutdown signal received")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Error().Err(err).Msg("graceful shutdown failed")
		return fmt.Errorf("graceful shutdown: %w", err)
	}

	log.Info().Msg("HTTP server stopped gracefully")

	return nil
}

// traceShutdownTimeout bounds how long the process waits for the last batch of
// spans to leave. It is short by design: a collector that is unreachable during
// shutdown must not hold the service open past the point where it has stopped
// serving.
const traceShutdownTimeout = 5 * time.Second

// shutdownTracing flushes the spans the provider still holds and records a
// failure at this layer, the one that stops: nothing below retries it and the
// process is exiting.
func shutdownTracing(shutdown func(context.Context) error, logger zerolog.Logger) {
	// The logger arrives bare from run: this function owns the func field of its
	// own events (docs/patterns.md §2).
	log := logger.With().Str("func", "shutdownTracing").Logger()

	ctx, cancel := context.WithTimeout(context.Background(), traceShutdownTimeout)
	defer cancel()

	if err := shutdown(ctx); err != nil {
		log.Error().Err(err).Msg("tracing shutdown failed")
	}
}

// startServer serves the API until Shutdown is called. It runs on its own
// goroutine so run can wait for the shutdown signal or for this failure, and it
// returns instead of exiting so the defers in run still flush the spans.
// A server closed by Shutdown is the expected outcome and returns nil.
func startServer(logger zerolog.Logger, server *http.Server, port string) error {
	// The logger arrives bare from run: this function owns the func field of its
	// own events (docs/patterns.md §2).
	log := logger.With().Str("func", "startServer").Logger()

	log.Info().Str("port", port).Msg("starting HTTP server")
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Error().Err(err).Msg("HTTP server failed")
		return fmt.Errorf("start HTTP server on port %s: %w", port, err)
	}

	return nil
}

// redactedDSN is the fixed string redactDSN logs for a database URL it cannot
// parse. The unparsable text is never echoed: a libpq keyword string such as
// "host=db password=secret" does not parse as a URL, and that string is exactly
// where a plaintext password lives.
const redactedDSN = "postgres://<redacted>"

// redactDSN strips the credentials out of a database URL so the startup log can
// name the target without leaking a password, which docs/patterns.md §2 forbids.
// The user info and every query parameter whose name contains "password" are
// dropped; scheme, host, port, database name, and the remaining query parameters
// stay, so an operator can still tell which database the server dialed.
//
// An empty URL stays empty: there is nothing to redact and nothing to leak. A
// value that does not parse as a URL, or that parses without a scheme, becomes
// the fixed redactedDSN instead of the input.
func redactDSN(databaseURL string) string {
	if databaseURL == "" {
		return ""
	}

	parsed, err := url.Parse(databaseURL)
	if err != nil || parsed.Scheme == "" {
		return redactedDSN
	}

	// Clearing User removes both the user name and the password.
	parsed.User = nil

	query := parsed.Query()
	stripped := false
	for name := range query {
		if strings.Contains(strings.ToLower(name), "password") {
			query.Del(name)
			stripped = true
		}
	}
	if stripped {
		parsed.RawQuery = query.Encode()
	}

	return parsed.String()
}
