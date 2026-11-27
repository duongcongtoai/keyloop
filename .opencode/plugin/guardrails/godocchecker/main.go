package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"
)

const version = "0.1.0"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

type stringList []string

func (s *stringList) String() string { return fmt.Sprint(*s) }

func (s *stringList) Set(value string) error {
	*s = append(*s, value)
	return nil
}

func run(args []string, stdout, stderr *os.File) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}

	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprintln(stdout, usage)
		return 0
	case "--version", "version":
		fmt.Fprintln(stdout, version)
		return 0
	case "check":
		return runCheck(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "godocchecker: unknown command %q\n\n%s\n", args[0], usage)
		return 2
	}
}

const usage = `godocchecker - require godoc on newly added Go declarations (funcs, methods, types)

usage:
  godocchecker check [flags]

flags:
  --repo PATH            repository path (default ".")
  --base REF             base revision; "EMPTY" means the empty tree (default "HEAD")
  --head REF             head revision; "WORKTREE" means the working tree (default "WORKTREE")
  --include GLOB         file glob to include (repeatable, default "**/*.go")
  --exclude GLOB         file glob to exclude (repeatable; vendor, generated, node_modules by default)
  --exported-only        only require godoc on exported declarations
  --require-name-prefix  require the doc comment to start with the declaration name (default true)
  --format FORMAT        output format: text or json (default "text")
  --timeout DURATION     overall timeout (default 60s)

exit codes:
  0  passed
  1  violations found
  2  usage or runtime error
  3  timeout`

func runCheck(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprintln(stderr, usage) }

	var include, exclude stringList
	var opts Options
	var format string
	var timeout time.Duration

	fs.StringVar(&opts.Repo, "repo", ".", "repository path")
	fs.StringVar(&opts.Base, "base", "HEAD", "base revision")
	fs.StringVar(&opts.Head, "head", worktreeRev, "head revision")
	fs.Var(&include, "include", "file glob to include (repeatable)")
	fs.Var(&exclude, "exclude", "file glob to exclude (repeatable)")
	fs.BoolVar(&opts.ExportedOnly, "exported-only", false, "only require godoc on exported declarations")
	fs.BoolVar(&opts.RequireNamePrefix, "require-name-prefix", true, "require doc comment to start with the declaration name")
	fs.StringVar(&format, "format", "text", "output format: text or json")
	fs.DurationVar(&timeout, "timeout", 60*time.Second, "overall timeout")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "godocchecker: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	if format != "text" && format != "json" {
		fmt.Fprintf(stderr, "godocchecker: invalid --format %q (want text or json)\n", format)
		return 2
	}

	opts.Include = include
	opts.Exclude = exclude

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	result, err := Run(ctx, opts)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			fmt.Fprintf(stderr, "godocchecker: timed out after %s\n", timeout)
			return 3
		}
		fmt.Fprintf(stderr, "godocchecker: %v\n", err)
		return 2
	}

	if format == "json" {
		if err := writeJSON(stdout, result); err != nil {
			fmt.Fprintf(stderr, "godocchecker: writing json: %v\n", err)
			return 2
		}
	} else {
		writeText(stdout, result)
	}

	if result.Status == statusFailed {
		return 1
	}
	return 0
}
