package main

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRunRequiresDatabaseURL pins the fail-fast contract: without DATABASE_URL the
// command reports the missing variable and never dials a database, because the
// binary carries no connection string of its own. The Makefile owns the
// development default, so an unset variable is an operator mistake, not a request
// for the development database (docs/patterns.md §11).
func TestRunRequiresDatabaseURL(t *testing.T) {
	tests := []struct {
		// name describes how DATABASE_URL is missing.
		name string
		// keepEmpty leaves the variable exported as the empty string; otherwise the
		// case removes it entirely, the way a bare shell would.
		keepEmpty bool
	}{
		{name: "exported empty", keepEmpty: true},
		{name: "not exported"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DATABASE_URL", "")
			if !tc.keepEmpty {
				require.NoError(t, os.Unsetenv("DATABASE_URL"))
			}

			err := run(context.Background())

			require.Error(t, err, "run must refuse to guess a database")
			assert.Equal(t, "DATABASE_URL is required", err.Error())
		})
	}
}
