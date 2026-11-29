// Package main implements cmd/harness, the single acceptance entry point for the
// scheduler API. It runs the eight HTTP scenarios in internal/harness, and either
// drives the server process itself or points at a server that is already running.
//
// Mode selection: with no -url and no SERVER_URL the command manages its own
// server (build ./cmd/server into a temporary directory, pick a free loopback
// port, start it, wait for /health, run the scenarios, shut it down, print the
// server log tail on failure, and clean up on Ctrl-C). With -url or SERVER_URL it
// runs the scenarios against that server without touching any process, which is
// how a deployed or staging environment is verified.
//
// Managed mode must be told which database to start its server against: the
// resolved -database-url (which defaults to $DATABASE_URL) has to be non-empty,
// because the command carries no DSN default of its own. External mode requires
// no DSN at all: the server it drives already has a database.
//
// Managed mode can additionally instrument the server it builds: -coverprofile
// compiles it with -cover, points the process at a $GOCOVERDIR inside the
// temporary directory, and converts the coverage data the server flushes as it
// exits into a Go text coverage profile at the requested path. The flag is
// rejected in external mode, where the command owns no process.
//
// Exit codes: 0 when every scenario passed, 1 when the scenarios ran and at least
// one failed, and 2 on an infrastructure failure (build, start, readiness, a
// harness transport error, a coverage profile that could not be written, or an
// interrupt that stopped the run). In external mode only a transport error can
// produce 2.
package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/duongcongtoai/keyloop/internal/harness"
)

// Exit codes returned to the operating system.
const (
	// exitSuccess means every scenario passed.
	exitSuccess = 0
	// exitScenarioFailed means the scenarios ran, but at least one failed.
	exitScenarioFailed = 1
	// exitInfraFailed means the run could not judge the scenarios: the build
	// failed, the managed server did not start or did not become ready, a
	// request could not be made at all, a coverage profile could not be written,
	// or the run was interrupted.
	exitInfraFailed = 2
)

// Defaults and tuning constants for the run.
const (
	// defaultReadyTimeout is how long -ready-timeout waits for /health.
	defaultReadyTimeout = 30 * time.Second
	// defaultRunTimeout is how long -timeout allows for the whole run.
	defaultRunTimeout = 5 * time.Minute
	// readyPollInterval is how often waitReady probes /health.
	readyPollInterval = 250 * time.Millisecond
	// probeTimeout bounds one /health request.
	probeTimeout = 2 * time.Second
	// maxBodySnippetBytes is the longest response body excerpt probeHealth keeps.
	maxBodySnippetBytes = 512
	// readyWindowPrecision rounds the readiness window named by a timeout message, so
	// the text stays stable however close the deadline is.
	readyWindowPrecision = 100 * time.Millisecond
	// scenarioTimeout bounds one scenario request.
	scenarioTimeout = 10 * time.Second
	// stopGrace is how long a managed server gets to exit after SIGTERM before it
	// is killed, in both stopServer and Cmd.WaitDelay.
	stopGrace = 5 * time.Second
	// tailLines is how many server log lines a failing managed run prints.
	tailLines = 60
	// maxLogLineBytes is the longest single log line tailFile can read.
	maxLogLineBytes = 1 << 20
	// tempDirPattern prefixes the temporary directory holding the binary and log.
	tempDirPattern = "keyloop-harness-"
	// binName is the built server binary inside the temporary directory.
	binName = "server"
	// logName is the captured server output inside the temporary directory.
	logName = "server.log"
	// coverDirName is the directory inside the temporary directory that holds the
	// binary coverage data an instrumented server writes, and that is handed to it
	// as $GOCOVERDIR. The tool refuses to write when the directory is missing.
	coverDirName = "covdata"
	// covmetaPrefix names the files an instrumented binary writes when it flushes
	// coverage data at exit. A $GOCOVERDIR without one holds nothing to convert.
	covmetaPrefix = "covmeta."
	// covdataTextfmt is the `go tool covdata` subcommand that turns binary
	// coverage data into the standard Go text profile format.
	covdataTextfmt = "textfmt"
	// coverDirMode is the permission of the coverage directory: the server process
	// has to be able to write its data into it.
	coverDirMode = 0o755
	// healthPath is the endpoint waitReady polls.
	healthPath = "/health"
)

// config holds the resolved command-line flags.
type config struct {
	// serverURL selects the mode: non-empty runs external mode against it, empty
	// manages a server.
	serverURL string
	// databaseURL is the DATABASE_URL handed to a managed server. It is required in
	// managed mode and may stay empty in external mode.
	databaseURL string
	// port is the loopback port for a managed server; 0 picks a free one.
	port int
	// readyTimeout bounds the wait for a managed server to answer 200 on /health.
	readyTimeout time.Duration
	// timeout bounds the whole run, including the build and the scenarios.
	timeout time.Duration
	// keepLogs retains the temporary directory and prints its path.
	keepLogs bool
	// coverprofile is the path a managed run writes a Go text coverage profile of
	// the server it builds to; empty instruments nothing and converts nothing.
	coverprofile string
}

// main resolves the flags and runs the scenarios in the mode the -url flag (or
// SERVER_URL) selects.
func main() {
	cfg, err := parseFlags(os.Args[1:])
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(exitSuccess)
		}
		fmt.Fprintf(os.Stderr, "harness: %v\n", err)
		os.Exit(exitInfraFailed)
	}

	// Ctrl-C or SIGTERM cancels ctx, which stops a managed server and aborts the
	// scenarios; the cleanup deferred in runManaged still prints the log tail.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	runCtx, cancel := context.WithTimeout(ctx, cfg.timeout)
	defer cancel()

	var code int
	if cfg.serverURL == "" {
		code, err = runManaged(runCtx, cfg, os.Stdout, os.Stderr)
	} else {
		code, err = runExternal(runCtx, cfg, os.Stdout)
	}
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			fmt.Fprintln(os.Stderr, "harness: interrupted")
		}
		fmt.Fprintf(os.Stderr, "harness: %v\n", err)
	}
	os.Exit(code)
}

// parseFlags registers the command-line flags on a dedicated FlagSet and returns
// the validated config. It returns flag.ErrHelp after printing usage for -h.
func parseFlags(args []string) (config, error) {
	var cfg config
	fs := flag.NewFlagSet("harness", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	// Each flag's usage string is its documentation; `go run ./cmd/harness -h`
	// prints them.
	fs.StringVar(&cfg.serverURL, "url", envOr("SERVER_URL", ""),
		"base URL of an already running server; when empty the command builds, starts, "+
			"and stops its own server")
	fs.StringVar(&cfg.databaseURL, "database-url", envOr("DATABASE_URL", ""),
		"managed mode: Postgres connection string handed to the server as DATABASE_URL; "+
			"it defaults to $DATABASE_URL and must already be reachable")
	fs.IntVar(&cfg.port, "port", 0,
		"managed mode: loopback port for the server; 0 picks a free one so concurrent runs do not collide")
	fs.DurationVar(&cfg.readyTimeout, "ready-timeout", defaultReadyTimeout,
		"managed mode: how long to wait for GET /health to answer 200 before the run fails")
	fs.DurationVar(&cfg.timeout, "timeout", defaultRunTimeout,
		"deadline for the whole run, including the build and every scenario")
	fs.BoolVar(&cfg.keepLogs, "keep-logs", false,
		"managed mode: keep the temporary directory and print its path instead of removing it")
	fs.StringVar(&cfg.coverprofile, "coverprofile", "",
		"managed mode: write a Go text coverage profile of the server to this path "+
			"(builds the server with -cover and converts $GOCOVERDIR with go tool covdata textfmt)")

	if err := fs.Parse(args); err != nil {
		return cfg, err
	}
	if cfg.port < 0 || cfg.port > 65535 {
		return cfg, fmt.Errorf("-port must be between 0 and 65535, got %d", cfg.port)
	}
	if cfg.readyTimeout <= 0 {
		return cfg, errors.New("-ready-timeout must be positive")
	}
	if cfg.timeout <= 0 {
		return cfg, errors.New("-timeout must be positive")
	}
	// Only managed mode needs a database: it is the mode that hands DATABASE_URL to
	// a server process it starts. External mode runs scenarios against a server that
	// already has one, so an empty value there is fine.
	if cfg.serverURL == "" && cfg.databaseURL == "" {
		return cfg, errors.New("managed mode needs a database: set DATABASE_URL or pass -database-url")
	}
	if cfg.coverprofile != "" && cfg.serverURL != "" {
		return cfg, errors.New("-coverprofile requires managed mode (do not pass -url)")
	}
	return cfg, nil
}

// envOr returns the value of environment variable key, or fallback when it is
// unset or empty.
func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

// runExternal executes the scenarios against the server named by -url and manages
// no process, so there is no server log to print. The only exit code 2 it can
// produce is a transport error.
func runExternal(ctx context.Context, cfg config, stdout io.Writer) (int, error) {
	baseURL := strings.TrimRight(cfg.serverURL, "/")
	_, _ = fmt.Fprintf(stdout, "running scenarios against the existing server at %s\n", baseURL)
	return runScenarios(ctx, baseURL, stdout)
}

// runManaged builds and starts a server, waits for it, runs the scenarios, and
// always stops it again. On a non-zero code it prints the tail of the server log
// to stderr; a build or start failure has no log to print.
func runManaged(ctx context.Context, cfg config, stdout, stderr io.Writer) (code int, err error) {
	dir, err := os.MkdirTemp("", tempDirPattern)
	if err != nil {
		return exitInfraFailed, fmt.Errorf("create the temporary directory: %w", err)
	}
	if cfg.keepLogs {
		defer func() { _, _ = fmt.Fprintf(stdout, "logs kept in %s\n", dir) }()
	} else {
		defer func() {
			if rerr := os.RemoveAll(dir); rerr != nil {
				_, _ = fmt.Fprintf(stderr, "harness: failed to remove %s: %v\n", dir, rerr)
			}
		}()
	}

	// The coverage setup happens before anything is built: the profile path is
	// resolved so a path the harness cannot use fails without costing a build and a
	// server lifetime, and it stays anchored to the harness's working directory
	// rather than to the temporary directory the run removes. The directory has to
	// exist before the process starts, or the instrumented binary emits nothing.
	var profilePath string
	coverDir := ""
	if cfg.coverprofile != "" {
		if profilePath, err = filepath.Abs(cfg.coverprofile); err != nil {
			return exitInfraFailed, fmt.Errorf("resolve -coverprofile %s: %w", cfg.coverprofile, err)
		}
		if coverDir, err = prepareCoverDir(dir); err != nil {
			return exitInfraFailed, err
		}
	}

	_, _ = fmt.Fprintln(stdout, "building ./cmd/server")
	bin, err := buildServer(ctx, dir, coverDir != "")
	if err != nil {
		return exitInfraFailed, err
	}

	port := cfg.port
	if port == 0 {
		if port, err = pickPort(); err != nil {
			return exitInfraFailed, err
		}
	}

	logPath := filepath.Join(dir, logName)
	_, _ = fmt.Fprintf(stdout, "starting server on 127.0.0.1:%d, logging to %s\n", port, logPath)
	srv, err := startServer(ctx, bin, logPath, cfg.databaseURL, port, coverDir)
	if err != nil {
		return exitInfraFailed, err
	}

	// Registered after the directory cleanup, so the server is stopped and its log
	// tail printed before the temporary directory disappears.
	defer func() {
		// A cancelled run makes Cmd.Wait report ctx.Err() even though the server
		// exited cleanly on SIGTERM, so only an unexpected stop is worth reporting.
		if serr := stopServer(srv); serr != nil && ctx.Err() == nil {
			_, _ = fmt.Fprintf(stderr, "harness: stopping the server: %v\n", serr)
			if code == exitSuccess {
				code = exitInfraFailed
				err = errors.Join(err, serr)
			}
		}
		if cerr := srv.closeLog(); cerr != nil {
			_, _ = fmt.Fprintf(stderr, "harness: closing the server log: %v\n", cerr)
		}
		// The instrumented server flushes its coverage data as it exits, so the
		// conversion has to happen after stopServer and, because the data lives in
		// the temporary directory, before the cleanup defer above removes it. A
		// conversion failure is an infrastructure failure only when the run itself
		// passed; a scenario failure stays a scenario failure.
		if coverDir != "" {
			if xerr := exportCoverage(ctx, coverDir, profilePath, stdout); xerr != nil {
				_, _ = fmt.Fprintf(stderr, "harness: writing the coverage profile: %v\n", xerr)
				if code == exitSuccess {
					code = exitInfraFailed
					err = errors.Join(err, xerr)
				}
			}
		}
		if code != exitSuccess {
			printLogTail(stderr, srv.logPath, tailLines)
		}
	}()

	baseURL := "http://127.0.0.1:" + strconv.Itoa(port)
	readyCtx, cancelReady := context.WithTimeout(ctx, cfg.readyTimeout)
	readyErr := waitReady(readyCtx, &http.Client{Timeout: probeTimeout}, baseURL+healthPath, srv.done, readyPollInterval)
	cancelReady()
	if readyErr != nil {
		return exitInfraFailed, fmt.Errorf("wait for the server to become ready: %w", readyErr)
	}

	_, _ = fmt.Fprintln(stdout, "server is ready; running scenarios")
	return runScenarios(ctx, baseURL, stdout)
}

// runScenarios executes every scenario against baseURL and renders the report in
// the established format: one [PASS]/[FAIL] line per scenario, then the summary
// block. Scenario failures give exit code 1; a transport error or an empty result
// set gives 2 because the run could not judge the API.
func runScenarios(ctx context.Context, baseURL string, stdout io.Writer) (int, error) {
	results, runErr := harness.Run(ctx, baseURL, &http.Client{Timeout: scenarioTimeout})
	failures := harness.Print(stdout, results)

	if runErr != nil {
		return exitInfraFailed, fmt.Errorf("run the scenarios: %w", runErr)
	}
	if len(results) == 0 {
		return exitInfraFailed, errors.New("run the scenarios: no scenario reported a result")
	}
	if failures > 0 {
		return exitScenarioFailed, fmt.Errorf("%d of %d scenarios failed", failures, len(results))
	}
	return exitSuccess, nil
}

// buildServer compiles ./cmd/server into dir and returns the binary path. With
// cover set the binary is instrumented, so it writes coverage data to $GOCOVERDIR
// as it exits. The error carries the compiler output so the caller can print it
// verbatim.
func buildServer(ctx context.Context, dir string, cover bool) (string, error) {
	bin := filepath.Join(dir, binName)
	cmd := exec.CommandContext(ctx, "go", buildArgs(bin, cover)...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		if detail := strings.TrimSpace(out.String()); detail != "" {
			return "", fmt.Errorf("build ./cmd/server: %w\n%s", err, detail)
		}
		return "", fmt.Errorf("build ./cmd/server: %w", err)
	}
	return bin, nil
}

// buildArgs returns the argument vector for the `go` command that compiles
// ./cmd/server into bin. Coverage instrumentation is the only variation: -cover
// instruments every package of this module by default, so no -coverpkg is needed.
func buildArgs(bin string, cover bool) []string {
	args := []string{"build"}
	if cover {
		args = append(args, "-cover")
	}
	return append(args, "-o", bin, "./cmd/server")
}

// prepareCoverDir creates the directory an instrumented server writes its binary
// coverage data into and returns its absolute path. The tool prints a warning and
// emits nothing when $GOCOVERDIR is missing, so the directory has to exist before
// the process starts.
func prepareCoverDir(dir string) (string, error) {
	coverDir := filepath.Join(dir, coverDirName)
	if err := os.MkdirAll(coverDir, coverDirMode); err != nil {
		return "", fmt.Errorf("create the coverage directory %s: %w", coverDir, err)
	}
	return coverDir, nil
}

// hasCovmeta reports whether coverDir holds at least one covmeta.* file, the
// marker an instrumented binary leaves when it flushes coverage data at exit. A
// directory that cannot be read is an error: the caller cannot tell whether there
// was anything to convert.
func hasCovmeta(coverDir string) (bool, error) {
	entries, err := os.ReadDir(coverDir)
	if err != nil {
		return false, fmt.Errorf("read the coverage directory %s: %w", coverDir, err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), covmetaPrefix) {
			return true, nil
		}
	}
	return false, nil
}

// textfmtArgs returns the argument vector for the `go` command that converts the
// binary coverage data in coverDir into the text profile at profilePath. The
// profile keeps the module import paths the test profiles use.
func textfmtArgs(coverDir, profilePath string) []string {
	return []string{"tool", "covdata", covdataTextfmt, "-i", coverDir, "-o", profilePath}
}

// exportCoverage writes the Go text coverage profile of the managed server to
// profilePath, converting what the instrumented process left in coverDir. A
// directory without a covmeta.* file means nothing was flushed, which happens when
// the server never reached its exit path; that is reported on stdout rather than
// failed, because there is nothing to write. The error carries the converter's
// output so the caller can print it verbatim.
func exportCoverage(ctx context.Context, coverDir, profilePath string, stdout io.Writer) error {
	have, err := hasCovmeta(coverDir)
	if err != nil {
		return err
	}
	if !have {
		_, _ = fmt.Fprintf(stdout, "the server wrote no coverage data; skipping %s\n", profilePath)
		return nil
	}

	cmd := exec.CommandContext(ctx, "go", textfmtArgs(coverDir, profilePath)...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		if detail := strings.TrimSpace(out.String()); detail != "" {
			return fmt.Errorf("convert the coverage profile: %w\n%s", err, detail)
		}
		return fmt.Errorf("convert the coverage profile: %w", err)
	}
	_, _ = fmt.Fprintf(stdout, "coverage profile written to %s\n", profilePath)
	return nil
}

// pickPort returns a TCP port that is free on the loopback interface at the time
// of the call. Nothing stops another process from binding it before the server
// does; the window is tiny and a collision surfaces as a readiness failure, so a
// retry is not worth the code.
func pickPort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("listen on a free loopback port: %w", err)
	}
	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		_ = listener.Close()
		return 0, fmt.Errorf("unexpected loopback listener address type %T", listener.Addr())
	}
	port := addr.Port
	if err := listener.Close(); err != nil {
		return 0, fmt.Errorf("release loopback port %d: %w", port, err)
	}
	return port, nil
}

// server is a running ./cmd/server process together with the log file it writes
// and the port it listens on.
type server struct {
	// cmd is the started process.
	cmd *exec.Cmd
	// logFile holds the write end the process inherited.
	logFile *os.File
	// logPath is the file the process appends stdout and stderr to.
	logPath string
	// done receives exactly one value, the result of Cmd.Wait, and is then
	// closed. It is buffered so the waiting goroutine never blocks.
	done chan error
}

// startServer creates logPath, launches bin with the environment serverEnv
// builds, and returns the running server. Both stdout and stderr go to the log
// file. A non-empty coverDir also sets GOCOVERDIR, the directory an
// instrumented binary flushes its coverage data to.
func startServer(ctx context.Context, bin, logPath, databaseURL string, port int, coverDir string) (*server, error) {
	logFile, err := os.Create(logPath)
	if err != nil {
		return nil, fmt.Errorf("create the server log file: %w", err)
	}

	cmd := exec.CommandContext(ctx, bin)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Env = serverEnv(os.Environ(), databaseURL, port, coverDir)
	// On cancellation (Ctrl-C or -timeout) ask for a graceful shutdown first.
	// Windows cannot deliver SIGTERM to a Go process, so kill it there.
	if runtime.GOOS == "windows" {
		cmd.Cancel = func() error { return cmd.Process.Kill() }
	} else {
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	}
	cmd.WaitDelay = stopGrace

	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return nil, fmt.Errorf("start %s: %w", bin, err)
	}

	srv := &server{
		cmd:     cmd,
		logFile: logFile,
		logPath: logPath,
		done:    make(chan error, 1),
	}
	go func() {
		waitErr := cmd.Wait()
		srv.done <- waitErr
		close(srv.done)
	}()
	return srv, nil
}

// serverEnv returns the environment handed to a managed server. The values are
// appended after base, and os/exec keeps the last value for a key, so they win over
// an inherited DATABASE_URL, PORT, or GOCOVERDIR. An empty coverDir leaves
// GOCOVERDIR unset, which is what an uninstrumented binary expects.
//
// OTEL_EXPORTER_OTLP_ENDPOINT is pinned to the empty value so the gate stays
// hermetic: a developer who exports it in their shell would otherwise run every
// scenario against a server that exports spans to their own collector, and the
// exporter's connect retries would perturb startup timings the scenarios do not
// account for. Empty is what tracing.Setup treats as "no tracing", so the server
// runs with the non-recording provider and never dials.
func serverEnv(base []string, databaseURL string, port int, coverDir string) []string {
	env := append(base,
		"DATABASE_URL="+databaseURL,
		"PORT="+strconv.Itoa(port),
		"LOG_LEVEL=info",
		"OTEL_EXPORTER_OTLP_ENDPOINT=",
	)
	if coverDir == "" {
		return env
	}
	return append(env, "GOCOVERDIR="+coverDir)
}

// stopServer shuts the process down: SIGTERM (Kill on Windows), up to stopGrace to
// exit, then Kill. It is safe to call when the process already exited, which is
// the normal case, and returns the error from Cmd.Wait.
func stopServer(srv *server) error {
	if srv == nil || srv.cmd == nil || srv.cmd.Process == nil {
		return nil
	}

	if runtime.GOOS == "windows" {
		if err := srv.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			_, _ = fmt.Fprintf(os.Stderr, "harness: killing the server: %v\n", err)
		}
	} else if err := srv.cmd.Process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
		_, _ = fmt.Fprintf(os.Stderr, "harness: signalling the server: %v\n", err)
	}

	select {
	case err := <-srv.done:
		return err
	case <-time.After(stopGrace):
	}

	_, _ = fmt.Fprintf(os.Stderr, "harness: server pid %d did not exit after SIGTERM, killing it\n", srv.cmd.Process.Pid)
	if err := srv.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return fmt.Errorf("kill server pid %d: %w", srv.cmd.Process.Pid, err)
	}

	select {
	case err := <-srv.done:
		return err
	case <-time.After(stopGrace):
		return fmt.Errorf("server pid %d did not exit after SIGKILL", srv.cmd.Process.Pid)
	}
}

// closeLog releases the parent's handle on the server log file. Calling it twice
// is harmless.
func (srv *server) closeLog() error {
	if srv == nil || srv.logFile == nil {
		return nil
	}
	err := srv.logFile.Close()
	srv.logFile = nil
	if err != nil {
		return fmt.Errorf("close %s: %w", srv.logPath, err)
	}
	return nil
}

// waitReady polls healthURL every interval until a GET answers 200, ctx expires, or
// done reports that the process exited. done delivers the result of Cmd.Wait,
// either as a value or by closing. An exit is detected immediately rather than at
// the next tick, so a server that dies on a bad DATABASE_URL fails in milliseconds
// instead of after -ready-timeout.
//
// A nil client means http.DefaultClient and an interval of zero or less means
// readyPollInterval.
//
// The timeout message names the last probe that completed rather than the last probe
// that was attempted. When ctx expires mid-request the in-flight probe reports only
// "context deadline exceeded", which would replace the 500 status or the transport
// error a reader needs to diagnose a server that never came up.
func waitReady(ctx context.Context, client *http.Client, healthURL string, done <-chan error, interval time.Duration) error {
	if client == nil {
		client = http.DefaultClient
	}
	if interval <= 0 {
		interval = readyPollInterval
	}
	window := readyWindowText(ctx)

	// lastResponseErr is the most recent completed probe outcome: a non-200 status with
	// a body excerpt, or a transport error such as a refused connection. It stays nil
	// only when no probe ever finished.
	var lastResponseErr error
	timer := time.NewTimer(interval)
	defer timer.Stop()

	for {
		err := probeHealth(ctx, client, healthURL)
		if err == nil {
			return nil
		}
		if probeCompleted(err, ctx.Err()) {
			lastResponseErr = err
		}

		select {
		case <-ctx.Done():
			return readyTimeoutError(healthURL, window, lastResponseErr, ctx.Err())
		case waitErr, open := <-done:
			return fmt.Errorf("server exited before becoming ready (%s, last probe: %v)",
				exitDetail(waitErr, open), describe(lastResponseErr))
		case <-timer.C:
			timer.Reset(interval)
		}
	}
}

// probeCompleted reports whether a failed probe still describes the server. A request
// that the caller's own context killed mid-flight is an artefact of the deadline, not a
// result, so it must not overwrite the previous outcome. A client timeout or a transport
// failure, which happen while ctx is still live, do count: they are what a server that
// stops answering looks like.
func probeCompleted(err, ctxErr error) bool {
	return ctxErr == nil || !errors.Is(err, ctxErr)
}

// readyWindowText renders how long ctx allows for the wait, as the " after 30s" clause of
// a timeout message. It returns "" when ctx carries no deadline, and " after 0s" when the
// deadline was already past at the time of the call.
func readyWindowText(ctx context.Context) string {
	deadline, ok := ctx.Deadline()
	if !ok {
		return ""
	}
	window := time.Until(deadline)
	if window < 0 {
		window = 0
	}
	precision := readyWindowPrecision
	if window < precision {
		precision = time.Millisecond
	}
	return " after " + window.Round(precision).String()
}

// readyTimeoutError renders the message a readiness timeout reports. window is the text
// from readyWindowText. cause is the context error and stays the outermost wrapped cause,
// so callers can still match it with errors.Is, while lastProbe carries what the server
// actually did, and is nil only when no probe ever completed.
func readyTimeoutError(healthURL, window string, lastProbe, cause error) error {
	if lastProbe == nil {
		// Nothing finished, so the context error is the whole story.
		return fmt.Errorf("no 200 from %s%s: %w", healthURL, window, cause)
	}
	return fmt.Errorf("no 200 from %s%s (last probe: %w): %w", healthURL, window, lastProbe, cause)
}

// probeHealth reports whether GET healthURL answers 200. A failure describes what the
// server did, not where it was asked: waitReady names the URL, and net/http already
// names it in a transport error. A non-200 keeps a short excerpt of the body so a
// half-started server is diagnosable.
func probeHealth(ctx context.Context, client *http.Client, healthURL string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
	if err != nil {
		return fmt.Errorf("build GET %s: %w", healthURL, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxBodySnippetBytes))
		if snippet := bodySnippet(body); snippet != "" {
			return fmt.Errorf("%s: %s", resp.Status, snippet)
		}
		return errors.New(resp.Status)
	}
	return nil
}

// bodySnippet renders a response body as one short line, so a server that answers with an
// HTML error page still produces a readable message.
func bodySnippet(body []byte) string {
	return strings.Join(strings.Fields(string(body)), " ")
}

// exitDetail describes how the server process went away.
func exitDetail(waitErr error, open bool) string {
	switch {
	case !open:
		return "process exited"
	case waitErr == nil:
		return "exit status 0"
	default:
		return waitErr.Error()
	}
}

// describe renders an error for a message, tolerating nil.
func describe(err error) string {
	if err == nil {
		return "no probe completed"
	}
	return err.Error()
}

// printLogTail writes the server log header and its last maxLines to w. An
// unreadable file is reported in place of the tail rather than hidden.
func printLogTail(w io.Writer, path string, maxLines int) {
	if _, err := fmt.Fprintf(w, "--- server log (last %d lines) ---\n", maxLines); err != nil {
		return
	}
	tail, err := tailFile(path, maxLines)
	if err != nil {
		_, _ = fmt.Fprintf(w, "%v\n", err)
		return
	}
	if tail == "" {
		_, _ = fmt.Fprintln(w, "(empty)")
		return
	}
	_, _ = fmt.Fprintln(w, tail)
}

// tailFile returns the last maxLines lines of the file at path, joined by newlines
// and without a trailing newline. A file with fewer lines returns all of it; an
// empty file or maxLines <= 0 returns "". A path that cannot be read returns an
// error.
func tailFile(path string, maxLines int) (string, error) {
	if maxLines <= 0 {
		return "", nil
	}
	file, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", path, err)
	}
	defer file.Close()

	// A ring buffer bounds the cost however large the log becomes.
	window := make([]string, maxLines)
	have := 0
	next := 0

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), maxLogLineBytes)
	for scanner.Scan() {
		window[next] = scanner.Text()
		next = (next + 1) % maxLines
		if have < maxLines {
			have++
		}
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}

	// next points one past the newest line, so the oldest kept line sits have
	// positions back.
	lines := make([]string, have)
	oldest := (next - have + maxLines) % maxLines
	for i := range lines {
		lines[i] = window[(oldest+i)%maxLines]
	}
	return strings.Join(lines, "\n"), nil
}
