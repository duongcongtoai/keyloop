// Command covermerge merges legacy text coverage profiles into one profile.
//
// The repository produces two profiles in the same format: `make test` writes
// cover-basic.out with `go test -coverprofile`, and the harness writes
// cover-harness.out from the server it builds with `-cover` (the counters that
// server collects in GOCOVERDIR are converted with `go tool covdata textfmt`).
// Both name files by module import path, so their blocks line up without any
// path normalisation.
//
// `go tool covdata merge` only merges binary covdata directories and `go tool
// cover` cannot merge text profiles, so this command does the text merge with
// the standard library alone. `make cover` runs it:
//
//	go run ./cmd/covermerge -o cover-combined.out cover-basic.out cover-harness.out
//
// Every input must declare a `mode:` header and all inputs must agree on that
// mode. Blocks are keyed by file and source range: mode set keeps the maximum
// count, modes count and atomic sum theirs. A profile that repeats a block, as
// `go test -coverprofile` does when one file is instrumented into several test
// binaries, is folded the same way. The output is sorted by file name, then
// start position, then end position, so it is stable across runs.
package main

import (
	"bufio"
	"bytes"
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Coverage counter modes a text profile header may declare.
const (
	// modeSet records whether a block ran: 0 or 1.
	modeSet = "set"
	// modeCount records how many times a block ran.
	modeCount = "count"
	// modeAtomic records how many times a block ran, counted with atomic adds.
	modeAtomic = "atomic"
)

const (
	// headerPrefix begins the mode line every profile must declare.
	headerPrefix = "mode: "
	// blockFormat describes one profile line in a parse error.
	blockFormat = "want <file>:<line>.<col>,<line>.<col> <numStmt> <count>"
	// headerFormat describes the mode line in a parse error.
	headerFormat = `want "mode: set", "mode: count", or "mode: atomic"`
	// tempSuffix patterns the temporary file writeMerged renames over its target.
	tempSuffix = ".tmp-*"
)

// key identifies an instrumented block: the file it belongs to and the source
// range it covers. Two profiles built from the same source declare the same
// keys, which is what makes them mergeable.
type key struct {
	// file is the source file named by the profile line.
	file string
	// startLine is the line the block starts on.
	startLine int
	// startCol is the column the block starts at.
	startCol int
	// endLine is the line the block ends on.
	endLine int
	// endCol is the column the block ends at.
	endCol int
}

// block is one instrumented basic block: where it is, how many statements it
// holds, and how many times it ran.
type block struct {
	// key is the file and source range the block covers, which is also the
	// merge key shared by every profile built from the same source.
	key
	// numStmt is the statement count the instrumentation recorded.
	numStmt int
	// count is the merged hit count.
	count int
}

// profile is one parsed text profile.
type profile struct {
	// mode is the counter mode the header declared.
	mode string
	// blocks are the profile's blocks in the order they were read.
	blocks []block
}

// entry is a merged block together with the profile that first declared it, so a
// disagreement can name both sides.
type entry struct {
	// source is the path of the profile that first declared the block.
	source string
	// block is the block merged over every profile read so far.
	block block
}

// input is a named profile to merge, so the merge can work from any reader while
// every failure still reports where its bytes came from.
type input struct {
	// name is the path the profile was read from, repeated in every error message.
	name string
	// reader is the profile's contents.
	reader io.Reader
}

// main merges the profiles named on the command line into the -o path.
func main() {
	err := run(os.Args[1:], os.Stdout)
	if errors.Is(err, flag.ErrHelp) {
		os.Exit(0)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "covermerge: %v\n", err)
		os.Exit(1)
	}
}

// run parses the command line and writes the merged profile to the -o path,
// printing that path on success. It fails when -o is empty and when no input
// profile is named; everything else is mergeFiles' error.
func run(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("covermerge", flag.ContinueOnError)
	fs.SetOutput(stdout)
	out := fs.String("o", "", "path of the combined profile to write (required)")
	fs.Usage = func() {
		_, _ = fmt.Fprintf(stdout, "usage: covermerge -o <combined.out> <profile> [profile ...]\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *out == "" {
		fs.Usage()
		return errors.New("-o must name the profile to write")
	}
	if fs.NArg() == 0 {
		fs.Usage()
		return errors.New("at least one input profile is required")
	}

	if err := mergeFiles(*out, fs.Args()); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "%s\n", *out)
	return nil
}

// mergeFiles opens every profile in paths, merges them, and writes the result to
// dest. The handles stay open until the merge is done; a merge reads a handful of
// profiles, so the descriptor count is not a concern.
func mergeFiles(dest string, paths []string) error {
	inputs := make([]input, 0, len(paths))
	for _, path := range paths {
		f, err := os.Open(path)
		if err != nil {
			// The *PathError os.Open returns already names the file, so the wrap
			// adds the action instead of repeating the path.
			return fmt.Errorf("read the input profile: %w", err)
		}
		defer f.Close()
		inputs = append(inputs, input{name: path, reader: f})
	}
	return writeMerged(dest, inputs...)
}

// writeMerged merges inputs and writes the result to path. The bytes go to a
// temporary file in the same directory that is renamed over path, so a failed
// merge never leaves a half-written profile behind.
func writeMerged(path string, inputs ...input) error {
	data, err := mergeProfiles(inputs...)
	if err != nil {
		return err
	}

	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+tempSuffix)
	if err != nil {
		return fmt.Errorf("create a temporary file in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	// After a successful rename the temporary name is gone and this is a no-op.
	defer func() { _ = os.Remove(tmpName) }()

	if err := writeAndClose(tmp, data); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}

// writeAndClose writes data to f, gives it the permissions a profile is normally
// read with, and closes it, so a failed close is reported instead of swallowed by
// a deferred call.
func writeAndClose(f *os.File, data []byte) error {
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %w", f.Name(), err)
	}
	if err := f.Chmod(0o644); err != nil {
		_ = f.Close()
		return fmt.Errorf("make %s readable: %w", f.Name(), err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close %s: %w", f.Name(), err)
	}
	return nil
}

// mergeProfiles parses every input profile and returns the combined profile: one
// header line, then each block exactly once, sorted. Every input must declare the
// same mode, and a block that appears in more than one input must declare the
// same statement count everywhere.
func mergeProfiles(inputs ...input) ([]byte, error) {
	if len(inputs) == 0 {
		return nil, errors.New("no input profiles to merge")
	}

	mode := ""
	modeSource := ""
	merged := make(map[key]entry)
	for _, in := range inputs {
		p, err := parseProfile(in.name, in.reader)
		if err != nil {
			return nil, err
		}
		if mode == "" {
			mode, modeSource = p.mode, in.name
		} else if p.mode != mode {
			return nil, fmt.Errorf("%s: mode %s does not match %s: mode %s", in.name, p.mode, modeSource, mode)
		}
		for _, b := range p.blocks {
			prev, seen := merged[b.key]
			if !seen {
				merged[b.key] = entry{source: in.name, block: b}
				continue
			}
			// The same range cannot cover a different number of statements: the
			// two profiles were instrumented from different source.
			if prev.block.numStmt != b.numStmt {
				return nil, fmt.Errorf("%s: block %s has %d statements, %s has %d: incompatible instrumentation",
					in.name, formatKey(b.key), b.numStmt, prev.source, prev.block.numStmt)
			}
			b.count = combine(mode, prev.block.count, b.count)
			merged[b.key] = entry{source: prev.source, block: b}
		}
	}

	blocks := make([]block, 0, len(merged))
	for _, e := range merged {
		blocks = append(blocks, e.block)
	}
	slices.SortFunc(blocks, compareBlocks)
	return render(mode, blocks), nil
}

// combine merges the counts two profiles report for the same block. Mode set
// keeps its boolean meaning: the maximum, clamped to 1 so a merged profile never
// claims a block ran more than once. Modes count and atomic add theirs.
func combine(mode string, a, b int) int {
	if mode == modeSet {
		return min(max(a, b), 1)
	}
	return a + b
}

// compareBlocks orders blocks by file name, then start position, then end
// position, so the output never depends on map iteration order.
func compareBlocks(a, b block) int {
	return cmp.Or(
		cmp.Compare(a.file, b.file),
		cmp.Compare(a.startLine, b.startLine),
		cmp.Compare(a.startCol, b.startCol),
		cmp.Compare(a.endLine, b.endLine),
		cmp.Compare(a.endCol, b.endCol),
	)
}

// render writes the merged profile: the header line, then one line per block in
// the order given.
func render(mode string, blocks []block) []byte {
	var out bytes.Buffer
	_, _ = fmt.Fprintf(&out, "%s%s\n", headerPrefix, mode)
	for _, b := range blocks {
		_, _ = fmt.Fprintf(&out, "%s %d %d\n", formatKey(b.key), b.numStmt, b.count)
	}
	return out.Bytes()
}

// formatKey renders a block position the way a profile line does.
func formatKey(k key) string {
	return fmt.Sprintf("%s:%d.%d,%d.%d", k.file, k.startLine, k.startCol, k.endLine, k.endCol)
}

// parseProfile reads one text profile from r. name is where the bytes came from
// and is repeated in every error. Blank lines are skipped and a profile that is
// only a header is valid, but a profile without a header is not.
func parseProfile(name string, r io.Reader) (profile, error) {
	p := profile{}
	scanner := bufio.NewScanner(r)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if p.mode == "" {
			mode, err := parseHeader(name, lineNo, line)
			if err != nil {
				return profile{}, err
			}
			p.mode = mode
			continue
		}
		b, err := parseBlock(name, lineNo, line)
		if err != nil {
			return profile{}, err
		}
		p.blocks = append(p.blocks, b)
	}
	if err := scanner.Err(); err != nil {
		return profile{}, fmt.Errorf("read %s: %w", name, err)
	}
	if p.mode == "" {
		return profile{}, fmt.Errorf("%s: missing the mode header line (%s)", name, headerFormat)
	}
	return p, nil
}

// parseHeader parses the mode line and returns the mode it declares.
func parseHeader(name string, lineNo int, line string) (string, error) {
	mode, ok := strings.CutPrefix(line, headerPrefix)
	if !ok {
		return "", lineError(name, lineNo, line, headerFormat)
	}
	switch mode {
	case modeSet, modeCount, modeAtomic:
		return mode, nil
	}
	return "", lineError(name, lineNo, line, headerFormat)
}

// parseBlock parses one profile line. The file name is everything before the
// last colon, which is the grammar `go tool cover` writes and reads.
func parseBlock(name string, lineNo int, line string) (block, error) {
	fields := strings.Fields(line)
	if len(fields) != 3 {
		return block{}, lineError(name, lineNo, line, blockFormat)
	}

	colon := strings.LastIndexByte(fields[0], ':')
	if colon <= 0 {
		return block{}, lineError(name, lineNo, line, "want a file name before the colon")
	}
	start, end, ok := strings.Cut(fields[0][colon+1:], ",")
	if !ok {
		return block{}, lineError(name, lineNo, line, "want <startLine>.<startCol>,<endLine>.<endCol> after the colon")
	}

	startLine, startCol, err := parsePosition(name, lineNo, line, "start", start)
	if err != nil {
		return block{}, err
	}
	endLine, endCol, err := parsePosition(name, lineNo, line, "end", end)
	if err != nil {
		return block{}, err
	}
	numStmt, err := parseNumber(name, lineNo, line, "numStmt", fields[1])
	if err != nil {
		return block{}, err
	}
	count, err := parseNumber(name, lineNo, line, "count", fields[2])
	if err != nil {
		return block{}, err
	}

	return block{
		key: key{
			file:      fields[0][:colon],
			startLine: startLine,
			startCol:  startCol,
			endLine:   endLine,
			endCol:    endCol,
		},
		numStmt: numStmt,
		count:   count,
	}, nil
}

// parsePosition parses one "<line>.<column>" end of a block's source range. field
// names the end in the error message.
func parsePosition(name string, lineNo int, line, field, text string) (int, int, error) {
	lineText, colText, ok := strings.Cut(text, ".")
	if !ok {
		return 0, 0, lineError(name, lineNo, line, field+" position must be <line>.<column>")
	}
	lineNumber, err := parseNumber(name, lineNo, line, field+" line", lineText)
	if err != nil {
		return 0, 0, err
	}
	col, err := parseNumber(name, lineNo, line, field+" column", colText)
	if err != nil {
		return 0, 0, err
	}
	return lineNumber, col, nil
}

// parseNumber parses one non-negative integer field of a profile line. field
// names the field in the error message.
func parseNumber(name string, lineNo int, line, field, text string) (int, error) {
	value, err := strconv.Atoi(text)
	if err != nil {
		return 0, lineError(name, lineNo, line, fmt.Sprintf("%s %q is not a number", field, text))
	}
	if value < 0 {
		return 0, lineError(name, lineNo, line, fmt.Sprintf("%s must not be negative, got %d", field, value))
	}
	return value, nil
}

// lineError is the error every malformed profile line reports: which profile,
// which line, what was wanted, and what the line said.
func lineError(name string, lineNo int, line, want string) error {
	return fmt.Errorf("%s: line %d: %s, got %q", name, lineNo, want, line)
}
