package harness

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// summaryBlock is the literal footer Print writes after the per-scenario lines.
// Tests concatenate it onto the expected output so the pin stays readable.
const summaryBlock = "\n=== Test Harness Summary ===\n"

// scenarioCount is the number of scenarios Run always reports: Run only returns
// early on a done context, and the eight scenarios otherwise run in order.
const scenarioCount = 8

// TestPrint pins the reporting contract cmd/harness turns into an exit code: one
// "[PASS] " or "[FAIL] " line per result, then the summary block, and a return
// value equal to the number of failed scenarios.
func TestPrint(t *testing.T) {
	tests := []struct {
		// name describes the result set handed to Print.
		name string
		// results are the scenarios to render.
		results []Result
		// wantFailures is the returned number of failed scenarios, which becomes
		// the process exit code.
		wantFailures int
		// want is the byte-for-byte expected output.
		want string
	}{
		{
			name: "every scenario passes",
			results: []Result{
				{Name: "1. Health Check", Passed: true, Detail: "health endpoint returned 200 OK with status ok"},
				{Name: "2. Reference Data", Passed: true, Detail: "found 1 dealership(s) and 3 service type(s)"},
				{Name: "3. Availability Check", Passed: true, Detail: "slot available successfully checked"},
			},
			wantFailures: 0,
			want: "[PASS] 1. Health Check: health endpoint returned 200 OK with status ok\n" +
				"[PASS] 2. Reference Data: found 1 dealership(s) and 3 service type(s)\n" +
				"[PASS] 3. Availability Check: slot available successfully checked\n" +
				summaryBlock + "3/3 scenarios passed\n",
		},
		{
			name: "one failure returns one",
			results: []Result{
				{Name: "1. Health Check", Passed: true, Detail: "ok"},
				{Name: "4. Create Appointment", Passed: false, Detail: "unexpected status 500: db down"},
			},
			wantFailures: 1,
			want: "[PASS] 1. Health Check: ok\n" +
				"[FAIL] 4. Create Appointment: unexpected status 500: db down\n" +
				summaryBlock + "1/2 scenarios passed\n",
		},
		{
			name: "two failures return two",
			results: []Result{
				{Name: "6. Concurrent Booking Conflict", Passed: false, Detail: "expected exactly 1 201 and 1 409"},
				{Name: "7. Business Rules Validation", Passed: false, Detail: "expected 422, got 500"},
				{Name: "8. Cancellation & Resource Release", Passed: true, Detail: "re-booked the released slot"},
			},
			wantFailures: 2,
			want: "[FAIL] 6. Concurrent Booking Conflict: expected exactly 1 201 and 1 409\n" +
				"[FAIL] 7. Business Rules Validation: expected 422, got 500\n" +
				"[PASS] 8. Cancellation & Resource Release: re-booked the released slot\n" +
				summaryBlock + "1/3 scenarios passed\n",
		},
		{
			name: "nothing ran reports 0/0",
			// An empty slice means Run stopped before the first scenario, which the
			// caller treats as an infrastructure failure by its own rule. Print
			// itself must still render a summary and report no failures.
			results:      []Result{},
			wantFailures: 0,
			want:         summaryBlock + "0/0 scenarios passed\n",
		},
		{
			name:         "a nil slice behaves like an empty one",
			results:      nil,
			wantFailures: 0,
			want:         summaryBlock + "0/0 scenarios passed\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder

			got := Print(&out, tc.results)

			assert.Equal(t, tc.wantFailures, got, "the return value is the exit code")
			assert.Equal(t, tc.want, out.String())

			lines := strings.Split(out.String(), "\n")
			var rendered int
			for _, line := range lines {
				if strings.HasPrefix(line, "[PASS] ") || strings.HasPrefix(line, "[FAIL] ") {
					rendered++
				}
			}
			assert.Equal(t, len(tc.results), rendered, "one status line per result")
		})
	}
}

// TestPrintReproducesDetailVerbatim proves the detail text reaches the output byte for
// byte. A detail holds server bodies and error strings that may contain percent signs
// and newlines; Print passes it as an argument, so fmt must never interpret it again.
func TestPrintReproducesDetailVerbatim(t *testing.T) {
	const detail = "unexpected status 500: 42% of the slots are free\n\t%s and %d stay literal\nnil result"
	results := []Result{{Name: "4. Create Appointment", Passed: false, Detail: detail}}

	var out strings.Builder
	require.Equal(t, 1, Print(&out, results))

	want := "[FAIL] 4. Create Appointment: " + detail + "\n" + summaryBlock + "0/1 scenarios passed\n"
	assert.Equal(t, want, out.String(), "the detail must be copied verbatim, not formatted")
	assert.NotContains(t, out.String(), "%!", "no fmt error verbs may appear")
}

// TestPrintEmptyDetail checks a Result with no detail still renders one clean status
// line: the fixed "Name: " separator, the empty detail, and a single newline. Nothing
// is doubled or left dangling, and the summary is unaffected.
func TestPrintEmptyDetail(t *testing.T) {
	results := []Result{
		{Name: "1. Health Check", Passed: true},
		{Name: "2. Reference Data", Passed: false},
	}

	var out strings.Builder
	require.Equal(t, 1, Print(&out, results))

	// The trailing space before the newline is the separator's space with an empty
	// detail after it; there is no second colon and no placeholder text.
	assert.Equal(t, "[PASS] 1. Health Check: \n[FAIL] 2. Reference Data: \n"+summaryBlock+"1/2 scenarios passed\n", out.String())
	assert.NotContains(t, out.String(), "::", "the separator colon must not be doubled")
	assert.NotContains(t, out.String(), "%!s", "an empty detail must not become a fmt error")

	for _, line := range strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n") {
		if !strings.HasPrefix(line, "[") {
			continue
		}
		assert.False(t, strings.HasSuffix(line, ":"), "status line %q ends in the separator", line)
		assert.Equal(t, 1, strings.Count(line, ": "), "one separator per status line: %q", line)
	}
}

// TestRunNilClientUsesTheDefaultClient proves the documented nil-client behaviour: Run
// substitutes a working client instead of dereferencing a nil *http.Client, and it
// produces exactly the outcome the explicit &http.Client{Timeout: 10 * time.Second}
// that cmd/harness passes would.
//
// The 10-second value itself cannot be observed without holding an endpoint open past
// the timeout, so it is deliberately not asserted here; what matters for the exit code
// is that a nil client yields a complete, working run.
func TestRunNilClientUsesTheDefaultClient(t *testing.T) {
	server := newHarnessServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/metrics":
			// Scenario 1 also scrapes the exposition, so the double has to
			// serve the scheduler families the real server exports.
			_, _ = w.Write([]byte("keyloop_http_requests_in_flight 0\n"))
		default:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("db down"))
		}
	})

	start := time.Now()
	results, err := Run(context.Background(), server.URL, nil)
	elapsed := time.Since(start)

	require.NoError(t, err, "a nil client is not a transport failure")
	require.Len(t, results, scenarioCount)
	// Scenario 1 passing is only possible if Run built a usable client for itself.
	assert.True(t, results[0].Passed, "the default client must reach /health: %s", results[0].Detail)
	// The bound is loose on purpose: a healthy loopback run finishes in well under a
	// second, so this only catches a client that blocks instead of a busy machine.
	assert.Less(t, elapsed, 20*time.Second, "the default client must not stall the run, took %s", elapsed)

	// Parity with the documented default: same scenario, same verdict.
	explicit, err := Run(context.Background(), server.URL, &http.Client{Timeout: 10 * time.Second})
	require.NoError(t, err)
	assert.Equal(t, verdicts(results), verdicts(explicit),
		"a nil client must behave like &http.Client{Timeout: 10s}")
}

// TestRunContextAlreadyCancelled checks the one failure mode Run reports: a caller that
// is already gone stops the run before any request is made, so nothing is reported as a
// scenario failure and the context error is handed back verbatim.
func TestRunContextAlreadyCancelled(t *testing.T) {
	var requests atomic.Int32
	server := newHarnessServer(t, func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNotImplemented)
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	results, err := Run(ctx, server.URL, &http.Client{Timeout: time.Second})

	assert.Empty(t, results, "a cancelled run must not report scenario results")
	require.Error(t, err)
	assert.True(t, errors.Is(err, context.Canceled), "the context error must stay inspectable, got %v", err)
	assert.Equal(t, context.Canceled, err)
	assert.Zero(t, requests.Load(), "no request may be made once the caller is gone")
}

// TestRunServerFailures covers the contract a failing environment must honour: the
// transport worked, so Run returns a nil error and one failed Result per scenario, each
// carrying a detail that names the problem. No scenario failure may panic and no
// scenario may be skipped silently.
func TestRunServerFailures(t *testing.T) {
	allFalse := make([]bool, scenarioCount)

	tests := []struct {
		// name describes the server the scenarios run against.
		name string
		// newTarget returns the base URL, closing its listener first for the
		// unreachable case.
		newTarget func(t *testing.T) string
		// wantPassed is the expected Passed flag per scenario, in execution order.
		wantPassed []bool
		// wantReference, wantAvailability and wantCreate are substrings the details
		// of scenarios 2, 3 and 4 must contain, so a failure is attributable.
		wantReference    string
		wantAvailability string
		wantCreate       string
	}{
		{
			name: "every route answers 500",
			newTarget: func(t *testing.T) string {
				return newHarnessServer(t, func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte("db down"))
				}).URL
			},
			wantPassed:       allFalse,
			wantReference:    "dealerships expected 200, got 500",
			wantAvailability: "expected status 200, got 500",
			wantCreate:       "unexpected status 500",
		},
		{
			name: "the server is healthy but returns invalid JSON",
			newTarget: func(t *testing.T) string {
				return newHarnessServer(t, func(w http.ResponseWriter, r *http.Request) {
					switch r.URL.Path {
					case "/health":
						_, _ = w.Write([]byte(`{"status":"ok"}`))
					case "/metrics":
						// Scenario 1 reads the exposition as text, so this
						// route is well-formed too.
						_, _ = w.Write([]byte("keyloop_http_requests_total{method=\"GET\",operation=\"health\",status=\"200\"} 1\n"))
					default:
						// 200 with a body no scenario can decode.
						_, _ = w.Write([]byte("<html>not json</html>"))
					}
				}).URL
			},
			// Only /health and /metrics are well-formed, so scenario 1 passes and
			// the rest fail.
			wantPassed:       []bool{true, false, false, false, false, false, false, false},
			wantReference:    "dealerships list is empty or invalid",
			wantAvailability: "failed to decode response",
			wantCreate:       "unexpected status 200",
		},
		{
			name: "nothing is listening",
			newTarget: func(t *testing.T) string {
				server := httptest.NewServer(http.NotFoundHandler())
				url := server.URL
				server.CloseClientConnections()
				server.Close()
				return url
			},
			wantPassed:       allFalse,
			wantReference:    "dealerships request error",
			wantAvailability: "request error",
			wantCreate:       "connection refused",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			baseURL := tc.newTarget(t)
			start := time.Now()

			results, err := Run(context.Background(), baseURL, &http.Client{Timeout: 2 * time.Second})

			require.NoError(t, err, "scenario failures are results, not run errors")
			require.Len(t, results, scenarioCount, "every scenario must report a result")
			assert.Less(t, time.Since(start), 20*time.Second, "retry loops must stay bounded")

			for i, r := range results {
				assert.NotEmpty(t, r.Name, "result %d needs a name", i)
				assert.NotEmpty(t, r.Detail, "result %q needs a detail explaining the outcome", r.Name)
				assert.True(t, strings.HasPrefix(r.Name, fmt.Sprintf("%d.", i+1)),
					"scenario %d is named %q", i+1, r.Name)
			}

			for i, want := range tc.wantPassed {
				assert.Equal(t, want, results[i].Passed, "scenario %q", results[i].Name)
			}

			assert.Contains(t, results[1].Detail, tc.wantReference)
			assert.Contains(t, results[2].Detail, tc.wantAvailability)
			assert.Contains(t, results[3].Detail, tc.wantCreate)

			// Scenario 5 depends on the appointment scenario 4 creates. With no
			// appointment it must degrade to a named skip rather than dereference an
			// empty id against the server.
			assert.Contains(t, results[4].Detail, "missing appointment ID")
		})
	}
}

// newHarnessServer starts an httptest server with handler and closes it with the test.
func newHarnessServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

// TestRunHealthScenarioChecksMetrics pins the metrics half of scenario 1: the
// acceptance gate must fail when a healthy server does not export the
// scheduler's own Prometheus families, so an instrumentation regression cannot
// pass the run unnoticed.
func TestRunHealthScenarioChecksMetrics(t *testing.T) {
	tests := []struct {
		// name describes what the server does with /metrics.
		name string
		// metrics serves the /metrics route; every other route answers the
		// health probe correctly so only the exposition is under test.
		metrics func(w http.ResponseWriter)
		// wantPassed is scenario 1's expected outcome.
		wantPassed bool
		// wantDetail is a substring the reported detail must contain.
		wantDetail string
	}{
		{
			name: "the exposition carries the scheduler series",
			metrics: func(w http.ResponseWriter) {
				_, _ = w.Write([]byte("keyloop_http_requests_total{method=\"GET\",operation=\"health\",status=\"200\"} 1\n"))
			},
			wantPassed: true,
			wantDetail: "/metrics exposed keyloop_http_ series",
		},
		{
			name: "the route does not exist",
			metrics: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusNotFound)
			},
			wantPassed: false,
			wantDetail: "metrics expected status 200, got 404",
		},
		{
			name: "the exposition has no scheduler series",
			metrics: func(w http.ResponseWriter) {
				_, _ = w.Write([]byte("go_goroutines 12\nprocess_cpu_seconds_total 0.01\n"))
			},
			wantPassed: false,
			wantDetail: "metrics exposition has no keyloop_http_ series",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := newHarnessServer(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/metrics" {
					tc.metrics(w)
					return
				}
				_, _ = w.Write([]byte(`{"status":"ok"}`))
			})

			results, err := Run(context.Background(), server.URL, &http.Client{Timeout: 2 * time.Second})

			require.NoError(t, err)
			require.Len(t, results, scenarioCount)
			assert.Equal(t, tc.wantPassed, results[0].Passed, "detail: %s", results[0].Detail)
			assert.Contains(t, results[0].Detail, tc.wantDetail)
		})
	}
}

// verdicts projects results onto their name and outcome so two runs can be compared
// without depending on the wording of the details.
func verdicts(results []Result) []string {
	out := make([]string, len(results))
	for i, r := range results {
		out[i] = fmt.Sprintf("%s passed=%t", r.Name, r.Passed)
	}
	return out
}
