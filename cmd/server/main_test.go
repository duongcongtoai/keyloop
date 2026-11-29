package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// userPassDSN is the shape of a full development DSN: user, password, port,
// database, and one query parameter, so a passing test proves every part except
// the credentials survives. The host and port are arbitrary: no command carries a
// default connection string any more, so the tests invent one.
const userPassDSN = "postgres://postgres:postgres@localhost:5432/keyloop?sslmode=disable"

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
