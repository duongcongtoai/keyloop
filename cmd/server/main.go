package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	dbprovider "github.com/duongcongtoai/helper/db/gorm"
	"github.com/duongcongtoai/helper/db/migrate"
	"github.com/duongcongtoai/helper/log"
	"github.com/duongcongtoai/helper/scheduler"
	"github.com/duongcongtoai/helper/scheduler/service"
	"gorm.io/driver/postgres"
	gormio "gorm.io/gorm"
)

// main starts the Unified Service Scheduler HTTP server.
func main() {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		databaseURL = "postgres://postgres:postgres@localhost:55432/keyloop?sslmode=disable"
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	logLevel := os.Getenv("LOG_LEVEL")
	if logLevel == "" {
		logLevel = "info"
	}

	logger := log.NewLogger(logLevel)

	ctx := context.Background()

	logger.Info().Str("dsn", databaseURL).Msg("connecting to database")
	gormDB, err := gormio.Open(postgres.Open(databaseURL), &gormio.Config{
		Logger: dbprovider.NewLogger(logger),
	})
	if err != nil {
		logger.Fatal().Err(err).Msg("failed to connect to database")
	}

	sqlDB, err := gormDB.DB()
	if err != nil {
		logger.Fatal().Err(err).Msg("failed to retrieve underlying sql.DB")
	}

	logger.Info().Msg("running database migrations")
	if err := migrate.Up(ctx, sqlDB); err != nil {
		logger.Fatal().Err(err).Msg("failed to apply database migrations")
	}

	provider := dbprovider.New(gormDB)

	logger.Info().Msg("seeding initial database data")
	if err := scheduler.SeedData(ctx, &provider); err != nil {
		logger.Fatal().Err(err).Msg("failed to seed database")
	}

	store := scheduler.NewGormStore(&provider)
	svc := service.NewBooking(store)
	handler := scheduler.NewHandler(svc, logger)

	mux := http.NewServeMux()
	handler.RegisterRoutes(mux)

	server := &http.Server{
		Addr:         ":" + port,
		Handler:      mux,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	shutdownChan := make(chan os.Signal, 1)
	signal.Notify(shutdownChan, os.Interrupt, syscall.SIGTERM)

	go func() {
		logger.Info().Str("port", port).Msg("starting HTTP server")
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Fatal().Err(err).Msg("HTTP server failed")
		}
	}()

	sig := <-shutdownChan
	logger.Info().Str("signal", sig.String()).Msg("shutdown signal received")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error().Err(err).Msg("graceful shutdown failed")
	} else {
		logger.Info().Msg("HTTP server stopped gracefully")
	}
}
