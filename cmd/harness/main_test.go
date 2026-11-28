package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPickPort checks that a picked port is a real loopback port: non-zero, in
// range, and bindable again immediately after pickPort releases it. Managed mode
// is worthless if the chosen port cannot be listened on, and free picks are what
// let two runs proceed at once instead of colliding on a fixed port.
func TestPickPort(t *testing.T) {
	for attempt := 1; attempt <= 3; attempt++ {
		port, err := pickPort()
		require.NoError(t, err, "attempt %d", attempt)
		assert.Greater(t, port, 0, "attempt %d must not report port 0", attempt)
		assert.LessOrEqual(t, port, 65535, "attempt %d", attempt)

		listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		require.NoError(t, err, "port %d from pickPort must be bindable", port)
		require.NoError(t, listener.Close(), "port %d must be releasable", port)
	}
}

// TestReadyTimeoutErrorPinsTheMessageShape pins the exact text the readiness timeout
// prints, which is the operator's only evidence about a server that never came up. The
// context error stays the cause, so the message keeps matching errors.Is while the status
// and body of the last completed probe stay readable.
func TestReadyTimeoutErrorPinsTheMessageShape(t *testing.T) {
	const healthURL = "http://127.0.0.1:1" + healthPath

	tests := []struct {
		// name describes the reported outcome.
		name string
		// window is the pre-rendered " after ..." clause, "" when ctx had no deadline.
		window string
		// lastProbe is the most recent completed probe, nil when none did.
		lastProbe error
		// cause is why the wait ended.
		cause error
		// want is the expected message.
		want string
	}{
		{
			name:      "a non-200 is reported with its status and body",
			window:    " after 30s",
			lastProbe: errors.New("500 Internal Server Error: still migrating"),
			cause:     context.DeadlineExceeded,
			want: "no 200 from " + healthURL +
				` after 30s (last probe: 500 Internal Server Error: still migrating): context deadline exceeded`,
		},
		{
			name:      "a transport error is reported verbatim",
			window:    " after 30s",
			lastProbe: errors.New(`Get "` + healthURL + `": dial tcp 127.0.0.1:1: connect: connection refused`),
			cause:     context.DeadlineExceeded,
			want: "no 200 from " + healthURL + ` after 30s (last probe: Get "` + healthURL +
				`": dial tcp 127.0.0.1:1: connect: connection refused): context deadline exceeded`,
		},
		{
			name:   "no completed probe falls back to the deadline alone",
			window: " after 30s",
			cause:  context.DeadlineExceeded,
			want:   "no 200 from " + healthURL + " after 30s: context deadline exceeded",
		},
		{
			name:      "a status with no body keeps just the status, and no window is named",
			lastProbe: errors.New("503 Service Unavailable"),
			cause:     context.Canceled,
			want: "no 200 from " + healthURL +
				" (last probe: 503 Service Unavailable): context canceled",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := readyTimeoutError(healthURL, tc.window, tc.lastProbe, tc.cause)

			assert.Equal(t, tc.want, err.Error())
			assert.True(t, errors.Is(err, tc.cause), "the cause must stay inspectable")
			if tc.lastProbe != nil {
				assert.True(t, errors.Is(err, tc.lastProbe), "the last probe must stay inspectable")
			}
		})
	}
}

// TestReadyWindowText covers how long a timeout message says the wait lasted: the
// rounded deadline when ctx has one, nothing when it does not, and 0s once it has
// passed. Sub-second windows keep millisecond precision so short waits are not
// reported as "after 0s".
func TestReadyWindowText(t *testing.T) {
	tests := []struct {
		// name describes the context.
		name string
		// allow is what context.WithTimeout is given; negative means "already past".
		allow time.Duration
		// plain passes a context with no deadline at all.
		plain bool
		// want is the expected text.
		want string
	}{
		{name: "the default ready timeout", allow: defaultReadyTimeout, want: " after 30s"},
		{name: "a short window keeps milliseconds", allow: 40 * time.Millisecond, want: " after 40ms"},
		{name: "an expired deadline is zero", allow: -time.Hour, want: " after 0s"},
		{name: "no deadline names no window", plain: true, want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			if !tc.plain {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, tc.allow)
				t.Cleanup(cancel)
			}
			assert.Equal(t, tc.want, readyWindowText(ctx))
		})
	}
}

// TestProbeCompleted covers which failed probes are worth remembering. A request the
// readiness context killed is an artefact of the deadline, while a client timeout happens
// while the context is still live and really does mean the server stopped answering.
func TestProbeCompleted(t *testing.T) {
	tests := []struct {
		// name describes the probe outcome.
		name string
		// err is the error probeHealth returned.
		err error
		// ctxErr is what the readiness context reported at the same moment.
		ctxErr error
		// want expects the outcome to be recorded.
		want bool
	}{
		{
			name: "a non-200 while ctx is live",
			err:  errors.New("GET url: 500 Internal Server Error: still migrating"),
			want: true,
		},
		{
			name: "a refused connection while ctx is live",
			err:  errors.New("GET url: dial tcp 127.0.0.1:1: connect: connection refused"),
			want: true,
		},
		{
			name: "a client timeout while ctx is still live",
			err:  &timeoutError{},
			want: true,
		},
		{
			name:   "a probe the deadline stopped",
			err:    context.DeadlineExceeded,
			ctxErr: context.DeadlineExceeded,
			want:   false,
		},
		{
			name:   "a probe an interrupt stopped",
			err:    context.Canceled,
			ctxErr: context.Canceled,
			want:   false,
		},
		{
			// The parent was interrupted while the probe failed on its own.
			name:   "an interrupt with an unrelated probe failure",
			err:    errors.New("500 Internal Server Error: still migrating"),
			ctxErr: context.Canceled,
			want:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, probeCompleted(tc.err, tc.ctxErr))
		})
	}
}

// timeoutError stands in for the error http.Client.Timeout produces: it matches
// context.DeadlineExceeded on its own, even though the caller's context is still live.
type timeoutError struct{}

// Error names the request that timed out.
func (*timeoutError) Error() string {
	return `Get "http://127.0.0.1:1/health": context deadline exceeded (Client.Timeout exceeded while awaiting headers)`
}

// Unwrap reports the deadline, the way net/url does for a client timeout.
func (*timeoutError) Unwrap() error { return context.DeadlineExceeded }

// TestProbeHealth pins what one readiness probe reports, because those strings are the
// evidence waitReady carries into its timeout message: 200 is success, a non-200 names the
// status plus a one-line body excerpt, and a request that never reached the server names
// the transport failure.
func TestProbeHealth(t *testing.T) {
	// A closed listener stands for an endpoint nothing is serving.
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	deadURL := dead.URL + healthPath
	dead.Close()

	tests := []struct {
		// name describes the outcome.
		name string
		// status is what the handler writes. Zero means no server, so url is probed.
		status int
		// body is the response body.
		body string
		// url is the address to probe when there is no test server.
		url string
		// wantEqual is the exact message, for the outcomes the test controls.
		wantEqual string
		// wantContains is a substring, for a transport message that names a port.
		wantContains string
	}{
		{
			name:   "200 is ready",
			status: http.StatusOK,
			body:   `{"status":"ok"}`,
		},
		{
			name:      "a non-200 names the status and the body",
			status:    http.StatusInternalServerError,
			body:      "still migrating",
			wantEqual: "500 Internal Server Error: still migrating",
		},
		{
			name:      "an HTML body collapses to one line",
			status:    http.StatusServiceUnavailable,
			body:      "<html>\n  <body>migrations pending</body>\n</html>",
			wantEqual: "503 Service Unavailable: <html> <body>migrations pending</body> </html>",
		},
		{
			name:      "an empty body keeps just the status",
			status:    http.StatusGatewayTimeout,
			wantEqual: "504 Gateway Timeout",
		},
		{
			// The limit belongs to the probe, not to bodySnippet: an error page must not
			// turn the readiness message into a wall of text.
			name:      "a long body is cut to the snippet limit",
			status:    http.StatusInternalServerError,
			body:      strings.Repeat("e", maxBodySnippetBytes+100),
			wantEqual: "500 Internal Server Error: " + strings.Repeat("e", maxBodySnippetBytes),
		},
		{
			name:         "an endpoint nobody serves reports the transport error",
			url:          deadURL,
			wantContains: "connection refused",
		},
		{
			name:         "an unusable URL is reported as such",
			url:          "http://exa mple/health",
			wantContains: "build GET",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			healthURL := tc.url
			if tc.status != 0 {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
				}))
				t.Cleanup(server.Close)
				healthURL = server.URL + healthPath
			}

			err := probeHealth(context.Background(), &http.Client{Timeout: probeTimeout}, healthURL)

			switch {
			case tc.wantEqual != "":
				require.Error(t, err)
				assert.Equal(t, tc.wantEqual, err.Error())
			case tc.wantContains != "":
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantContains)
			default:
				assert.NoError(t, err)
			}
			if err != nil {
				assert.NotContains(t, err.Error(), "\n", "a probe failure stays on one line")
			}
		})
	}
}

// TestBodySnippet covers the one-line rendering of a non-200 body: a server that is
// still booting answers with an HTML page, and the readiness error has to stay readable.
func TestBodySnippet(t *testing.T) {
	tests := []struct {
		// name describes the body.
		name string
		// body is the raw response.
		body string
		// want is the rendered snippet.
		want string
	}{
		{name: "plain text", body: "still migrating", want: "still migrating"},
		{name: "surrounding whitespace", body: "\n\tmigrating\n", want: "migrating"},
		{name: "an HTML page collapses to one line", body: "<html>\n  <body>migrating</body>\n</html>",
			want: "<html> <body>migrating</body> </html>"},
		{name: "an empty body stays empty", body: " \n ", want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, bodySnippet([]byte(tc.body)))
		})
	}
}

// TestWaitReadyKeepsProbingUntilHealthy proves the loop retries instead of failing
// on the first non-200, which is what lets a managed server finish migrations and
// seeding before the scenarios start.
func TestWaitReadyKeepsProbingUntilHealthy(t *testing.T) {
	var mu sync.Mutex
	probes := 0
	healthy := false

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		probes++
		if !healthy {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)

	go func() {
		time.Sleep(60 * time.Millisecond)
		mu.Lock()
		healthy = true
		mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)

	err := waitReady(ctx, &http.Client{Timeout: probeTimeout}, server.URL+healthPath, make(chan error), 10*time.Millisecond)
	require.NoError(t, err)

	mu.Lock()
	defer mu.Unlock()
	assert.Greater(t, probes, 1, "waitReady must poll again after a failed probe, got %d probes", probes)
}

// TestTailFile covers the log tail printed on a failing managed run: the last N
// lines in order, files shorter than N, and degenerate inputs.
func TestTailFile(t *testing.T) {
	longLine := strings.Repeat("x", 70*1024)

	tests := []struct {
		// name describes the log content and the requested tail size.
		name string
		// content is the exact file content.
		content string
		// maxLines is the requested tail size.
		maxLines int
		// want is the expected tail.
		want string
	}{
		{"file shorter than the tail", "a\nb\n", 5, "a\nb"},
		{"file exactly the tail size", "a\nb\nc\n", 3, "a\nb\nc"},
		{"file longer than the tail", "1\n2\n3\n4\n5\n", 2, "4\n5"},
		{"tail of one keeps only the last line", "1\n2\n3\n4\n5\n", 1, "5"},
		{"trailing newline is not a line", "a\nb\n", 2, "a\nb"},
		{"file without a trailing newline", "a\nb", 2, "a\nb"},
		{"blank lines count as lines", "a\n\nb\n", 2, "\nb"},
		{"carriage returns are stripped", "a\r\nb\r\n", 5, "a\nb"},
		{"empty file", "", 10, ""},
		{"zero lines requested", "a\nb\n", 0, ""},
		{"negative lines requested", "a\nb\n", -3, ""},
		{"line longer than the scanner default buffer", longLine + "\nlast\n", 2, longLine + "\nlast"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), logName)
			require.NoError(t, os.WriteFile(path, []byte(tc.content), 0o600))

			got, err := tailFile(path, tc.maxLines)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// TestTailFileMissingPath checks that an unreadable log is an error rather than a
// silent empty tail, so the caller can say so instead of printing nothing.
func TestTailFileMissingPath(t *testing.T) {
	got, err := tailFile(filepath.Join(t.TempDir(), "absent.log"), 10)
	assert.Error(t, err)
	assert.Empty(t, got)
	assert.Contains(t, err.Error(), "absent.log")
}

// TestPrintLogTail pins the header a failing run must print, the exact number of
// lines it holds, and the empty and unreadable cases.
func TestPrintLogTail(t *testing.T) {
	const totalLines = tailLines + 5

	dir := t.TempDir()
	path := filepath.Join(dir, logName)
	lines := make([]string, 0, totalLines)
	for i := 1; i <= totalLines; i++ {
		lines = append(lines, fmt.Sprintf("line %d", i))
	}
	require.NoError(t, os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600))

	var out strings.Builder
	printLogTail(&out, path, tailLines)
	body := out.String()

	header := "--- server log (last 60 lines) ---\n"
	assert.True(t, strings.HasPrefix(body, header), "unexpected header in %q", firstLine(body))

	tail := strings.Split(strings.TrimSuffix(strings.TrimPrefix(body, header), "\n"), "\n")
	assert.Len(t, tail, tailLines, "the tail must hold exactly the requested line count")
	assert.Equal(t, "line 6", tail[0], "lines before the tail must be dropped")
	assert.Equal(t, fmt.Sprintf("line %d", totalLines), tail[len(tail)-1])

	var empty strings.Builder
	emptyPath := filepath.Join(dir, "empty.log")
	require.NoError(t, os.WriteFile(emptyPath, nil, 0o600))
	printLogTail(&empty, emptyPath, tailLines)
	assert.Contains(t, empty.String(), "(empty)")

	var missing strings.Builder
	printLogTail(&missing, filepath.Join(dir, "nope.log"), tailLines)
	assert.Contains(t, missing.String(), "nope.log")
}

// firstLine returns the first line of s, for readable assertion messages.
func firstLine(s string) string {
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		return s[:idx]
	}
	return s
}

// TestParseFlags covers the documented flag set and the mode selection that
// replaces the old two-entry-point layout: no -url and no SERVER_URL means manage
// a server, either one means external mode.
func TestParseFlags(t *testing.T) {
	tests := []struct {
		// name describes the invocation.
		name string
		// urlEnv and dbEnv are the SERVER_URL and DATABASE_URL values.
		urlEnv string
		dbEnv  string
		// args are the command-line arguments.
		args []string
		// want is the expected config for a successful parse.
		want config
		// wantErr is a substring of the expected validation error.
		wantErr string
	}{
		{
			name: "no URL selects managed mode with defaults",
			args: nil,
			want: config{
				databaseURL:  defaultDatabaseURL,
				readyTimeout: defaultReadyTimeout,
				timeout:      defaultRunTimeout,
			},
		},
		{
			name:   "SERVER_URL selects external mode",
			urlEnv: "http://staging.example:8080",
			args:   nil,
			want: config{
				serverURL:    "http://staging.example:8080",
				databaseURL:  defaultDatabaseURL,
				readyTimeout: defaultReadyTimeout,
				timeout:      defaultRunTimeout,
			},
		},
		{
			name: "the url flag overrides SERVER_URL",
			args: []string{"-url", "http://127.0.0.1:9999"},
			want: config{
				serverURL:    "http://127.0.0.1:9999",
				databaseURL:  defaultDatabaseURL,
				readyTimeout: defaultReadyTimeout,
				timeout:      defaultRunTimeout,
			},
		},
		{
			name:  "managed tuning flags are parsed",
			dbEnv: "postgres://from/env",
			args: []string{
				"-database-url", "postgres://from/flag",
				"-port", "18080",
				"-ready-timeout", "45s",
				"-timeout", "10m",
				"-keep-logs",
			},
			want: config{
				databaseURL:  "postgres://from/flag",
				port:         18080,
				readyTimeout: 45 * time.Second,
				timeout:      10 * time.Minute,
				keepLogs:     true,
			},
		},
		{
			name:  "the database URL falls back to the environment",
			dbEnv: "postgres://from/env",
			args:  nil,
			want: config{
				databaseURL:  "postgres://from/env",
				readyTimeout: defaultReadyTimeout,
				timeout:      defaultRunTimeout,
			},
		},
		{
			name:    "a port above the maximum is rejected",
			args:    []string{"-port", "70000"},
			wantErr: "-port must be between 0 and 65535",
		},
		{
			name:    "a negative port is rejected",
			args:    []string{"-port", "-1"},
			wantErr: "-port must be between 0 and 65535",
		},
		{
			name:    "a non-positive ready timeout is rejected",
			args:    []string{"-ready-timeout", "0s"},
			wantErr: "-ready-timeout must be positive",
		},
		{
			name:    "a non-positive run timeout is rejected",
			args:    []string{"-timeout", "-1m"},
			wantErr: "-timeout must be positive",
		},
		{
			name:    "an empty database URL is rejected in managed mode",
			args:    []string{"-database-url", ""},
			wantErr: "-database-url must not be empty in managed mode",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SERVER_URL", tc.urlEnv)
			t.Setenv("DATABASE_URL", tc.dbEnv)

			got, err := parseFlags(tc.args)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// TestRunScenariosMapsFailureToExitCodeOne proves the exit-code contract without a
// database: a server that answers every route with 404 runs all eight scenarios,
// every one fails, and the result is a scenario failure rather than an
// infrastructure failure.
func TestRunScenariosMapsFailureToExitCodeOne(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(server.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)

	var out strings.Builder
	code, err := runScenarios(ctx, server.URL, &out)
	assert.Equal(t, exitScenarioFailed, code)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "scenarios failed")

	report := out.String()
	assert.Contains(t, report, "=== Test Harness Summary ===")
	assert.Contains(t, report, "0/8 scenarios passed")
	assert.NotContains(t, report, "[PASS]", "nothing should pass against a 404 server")
}
