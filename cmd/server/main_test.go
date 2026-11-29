package main

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// userPassDSN is the shape of a full development DSN: user, password, port,
// database, and one query parameter, so a passing test proves every part except
// the credentials survives. The host and port are arbitrary: no command carries a
// default connection string any more, so the tests invent one.
const userPassDSN = "postgres://postgres:postgres@localhost:5432/keyloop?sslmode=disable"

// TestStartServerIsNotFatal checks the process shape run depends on: a serve
// failure is returned as an error rather than exiting through os.Exit, so the
// deferred tracing flush in run still runs. The cases cover both outcomes
// ListenAndServe can hand back: ErrServerClosed and a listen failure.
func TestStartServerIsNotFatal(t *testing.T) {
	tests := []struct {
		// name describes the state the server meets.
		name string
		// addr is the address to bind.
		addr string
		// closed marks the server as shut down before serving starts, which is the
		// state run leaves it in when the shutdown signal wins the select.
		closed bool
		// occupy binds a listener to an ephemeral port first, so the bind fails.
		occupy bool
		// wantErr reports whether startServer must return an error.
		wantErr bool
		// wantContains is a substring the returned error must carry.
		wantContains string
	}{
		{
			name:   "a server closed by Shutdown is not a failure",
			addr:   "127.0.0.1:0",
			closed: true,
		},
		{
			name:         "an unparsable port is a failure",
			addr:         "127.0.0.1:99999",
			wantErr:      true,
			wantContains: "invalid port",
		},
		{
			name:         "a port another listener holds is a failure",
			occupy:       true,
			wantErr:      true,
			wantContains: "address already in use",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			addr := tc.addr
			if tc.occupy {
				ln, err := net.Listen("tcp", "127.0.0.1:0")
				require.NoError(t, err)
				defer func() { assert.NoError(t, ln.Close()) }()
				addr = ln.Addr().String()
			}

			server := &http.Server{Addr: addr}
			if tc.closed {
				require.NoError(t, server.Shutdown(context.Background()))
			}

			err := startServer(zerolog.Nop(), server, addr)

			if !tc.wantErr {
				assert.NoError(t, err, "ErrServerClosed must not be reported as a failure")
				return
			}

			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantContains)
			// The listen failure survives the wrap: run returns it to main, which
			// exits non-zero without touching the defers.
			assert.ErrorAs(t, err, new(*net.OpError))
		})
	}
}

// TestRedactDSN pins the startup log contract: the field still identifies the
// database, and no credential from the input reaches the output. Every case
// also asserts the password and the user name are absent, which is the whole
// reason the helper exists (docs/patterns.md §2 forbids logging full DSNs).
func TestRedactDSN(t *testing.T) {
	tests := []struct {
		// name describes the DSN shape under test.
		name string
		// databaseURL is the value the server read from the environment.
		databaseURL string
		// want is the exact string that may be logged.
		want string
		// secret is a substring that must never appear in the output.
		secret string
	}{
		{
			name:        "user and password",
			databaseURL: userPassDSN,
			want:        "postgres://localhost:5432/keyloop?sslmode=disable",
			secret:      "postgres:postgres@",
		},
		{
			name:        "user only",
			databaseURL: "postgres://alice@db.internal:5432/app",
			want:        "postgres://db.internal:5432/app",
			secret:      "alice",
		},
		{
			name:        "percent-encoded password",
			databaseURL: "postgresql://u:p%40ssw0rd@localhost:5432/app?sslmode=require",
			want:        "postgresql://localhost:5432/app?sslmode=require",
			secret:      "p%40ssw0rd",
		},
		{
			name:        "no user info at all",
			databaseURL: "postgres://localhost:5432/app?sslmode=require",
			want:        "postgres://localhost:5432/app?sslmode=require",
			secret:      "@",
		},
		{
			name:        "unix socket without a host",
			databaseURL: "postgres://appuser:secret@/keyloop?sslmode=disable",
			want:        "postgres:///keyloop?sslmode=disable",
			secret:      "secret",
		},
		{
			name:        "a password query parameter is stripped too",
			databaseURL: "postgres://localhost:5432/app?sslmode=disable&sslpassword=hunter2",
			want:        "postgres://localhost:5432/app?sslmode=disable",
			secret:      "hunter2",
		},
		{
			name:        "several query parameters keep their content",
			databaseURL: "postgres://u:p@localhost:5432/app?application_name=keyloop&sslmode=disable",
			want:        "postgres://localhost:5432/app?application_name=keyloop&sslmode=disable",
			secret:      "u:p@",
		},
		{
			name:        "a libpq keyword string is not echoed",
			databaseURL: "host=localhost port=5432 user=root password=secret",
			want:        redactedDSN,
			secret:      "secret",
		},
		{
			name:        "an invalid escape sequence is not echoed",
			databaseURL: "postgres://u:p@localhost/%zz",
			want:        redactedDSN,
			secret:      "p@",
		},
		{
			name:        "empty input stays empty",
			databaseURL: "",
			want:        "",
			secret:      "@",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := redactDSN(tc.databaseURL)

			assert.Equal(t, tc.want, got)
			assert.NotContains(t, got, tc.secret, "credentials must never reach the log")
			assert.NotContains(t, got, "password=", "no password parameter may survive")

			if tc.databaseURL != "" && tc.want != redactedDSN {
				require.Contains(t, got, "://", "a redacted URL must still name the target")
			}
		})
	}
}

// TestRedactDSNIsIdempotent checks the helper can be applied twice, because the
// logged value and the dialled value must not diverge on a second pass.
func TestRedactDSNIsIdempotent(t *testing.T) {
	tests := []struct {
		// name describes the DSN shape.
		name string
		// databaseURL is the value read from the environment.
		databaseURL string
	}{
		{name: "user and password", databaseURL: userPassDSN},
		{name: "no user info", databaseURL: "postgres://localhost:5432/app"},
		{name: "keyword string", databaseURL: "host=localhost user=root password=secret"},
		{name: "empty", databaseURL: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			once := redactDSN(tc.databaseURL)
			assert.Equal(t, once, redactDSN(once))
			assert.False(t, strings.Contains(once, "postgres:postgres@"),
				"the development password must not survive: %s", once)
		})
	}
}
