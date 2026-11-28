package cmd

import (
	"testing"
	"time"

	flag "github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDefault pins the documented pool defaults and proves they are the values
// AddFlags binds when no flag is passed, so the flag-free path (a server that
// never exposes pflags) and the flag-bound path cannot drift apart. Each case
// also asserts the zero Config disagrees, which is the reason Default exists:
// a zero MaxOpenConns means an unlimited pool.
func TestDefault(t *testing.T) {
	var flagBound Config
	fs := flag.NewFlagSet("db-cmd-test", flag.ContinueOnError)
	flagBound.AddFlags(fs)
	require.NoError(t, fs.Parse(nil), "parsing no flags must succeed")

	tests := []struct {
		// name is the Config field under test.
		name string
		// got projects the field out of a Config.
		got func(Config) any
		// want is the documented default value.
		want any
	}{
		{"MaxIdleConns", func(c Config) any { return c.MaxIdleConns }, 2},
		{"MaxOpenConns", func(c Config) any { return c.MaxOpenConns }, 50},
		{"ConnMaxLifetime", func(c Config) any { return c.ConnMaxLifetime }, 2 * time.Hour},
		{"ConnMaxIdleTime", func(c Config) any { return c.ConnMaxIdleTime }, 30 * time.Minute},
		{"QueryFields", func(c Config) any { return c.QueryFields }, true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.got(Default()), "Default must return the documented value")
			assert.Equal(t, tc.want, tc.got(flagBound), "AddFlags must default to the documented value")
			assert.NotEqual(t, tc.want, tc.got(Config{}), "the zero value must not already be safe")
		})
	}
}
