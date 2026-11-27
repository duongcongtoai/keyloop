package log

import (
	"time"

	"github.com/rs/zerolog"
)

// NewLogger creates a new logger with the provided log level
// If the log level is invalid, it will default to debug
// It add a console writer to the logger with no color and UTC time
func NewLogger(level string) zerolog.Logger {
	// Parse the log level
	zeroLogLevel, err := zerolog.ParseLevel(level)
	if err != nil {
		// If the log level is invalid, set it to debug
		zeroLogLevel = zerolog.DebugLevel
	}
	// Create a new console writer
	consoleWriter := zerolog.NewConsoleWriter()
	consoleWriter.NoColor = true
	consoleWriter.TimeFormat = time.RFC3339
	consoleWriter.TimeLocation = time.UTC
	return zerolog.New(consoleWriter).
		Level(zeroLogLevel).
		With().Timestamp().Logger()
}
