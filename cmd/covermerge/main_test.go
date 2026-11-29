package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// profileInputs names each body a.out, b.out, and so on, so an error message can
// be matched against the input that produced it.
func profileInputs(bodies ...string) []input {
	inputs := make([]input, 0, len(bodies))
	for i, body := range bodies {
		inputs = append(inputs, input{
			name:   fmt.Sprintf("%c.out", 'a'+i),
			reader: bytes.NewReader([]byte(body)),
		})
	}
	return inputs
}

// TestCoverMerge covers the merge itself: which blocks survive, how counts
// combine per mode, how the output is ordered, and the two ways two profiles can
// disagree.
func TestCoverMerge(t *testing.T) {
	tests := []struct {
		// name describes the merge under test.
		name string
		// bodies are the input profiles, named a.out, b.out, and so on.
		bodies []string
		// want is the whole merged profile.
		want string
		// wantErr is a substring of the failure, if the merge must fail.
		wantErr string
	}{
		{
			name:   "disjoint blocks merge into one profile",
			bodies: []string{"mode: set\nx.go:1.1,2.2 1 1\n", "mode: set\nx.go:3.1,4.2 2 0\n"},
			want:   "mode: set\nx.go:1.1,2.2 1 1\nx.go:3.1,4.2 2 0\n",
		},
		{
			name: "module import paths are kept verbatim",
			bodies: []string{
				"mode: set\ngithub.com/duongcongtoai/keyloop/internal/scheduler/service/service.go:10.2,12.3 3 0\n",
				"mode: set\ngithub.com/duongcongtoai/keyloop/internal/scheduler/service/service.go:10.2,12.3 3 1\n",
			},
			want: "mode: set\ngithub.com/duongcongtoai/keyloop/internal/scheduler/service/service.go:10.2,12.3 3 1\n",
		},
		{
			name:   "mode set takes the maximum so a covered block stays covered",
			bodies: []string{"mode: set\nx.go:1.1,2.2 1 0\n", "mode: set\nx.go:1.1,2.2 1 1\n"},
			want:   "mode: set\nx.go:1.1,2.2 1 1\n",
		},
		{
			name:   "mode set takes the maximum whichever profile comes first",
			bodies: []string{"mode: set\nx.go:1.1,2.2 1 1\n", "mode: set\nx.go:1.1,2.2 1 0\n"},
			want:   "mode: set\nx.go:1.1,2.2 1 1\n",
		},
		{
			name:   "mode set never counts a block more than once",
			bodies: []string{"mode: set\nx.go:1.1,2.2 1 1\n", "mode: set\nx.go:1.1,2.2 1 1\n"},
			want:   "mode: set\nx.go:1.1,2.2 1 1\n",
		},
		{
			name:   "mode count sums the counts",
			bodies: []string{"mode: count\nx.go:1.1,2.2 1 2\n", "mode: count\nx.go:1.1,2.2 1 3\n"},
			want:   "mode: count\nx.go:1.1,2.2 1 5\n",
		},
		{
			name:   "mode atomic sums the counts",
			bodies: []string{"mode: atomic\nx.go:1.1,2.2 1 1\n", "mode: atomic\nx.go:1.1,2.2 1 2\n"},
			want:   "mode: atomic\nx.go:1.1,2.2 1 3\n",
		},
		{
			name:   "a block repeated inside one profile is merged the same way",
			bodies: []string{"mode: count\nx.go:1.1,2.2 1 2\nx.go:1.1,2.2 1 3\n"},
			want:   "mode: count\nx.go:1.1,2.2 1 5\n",
		},
		{
			name:   "a header-only profile contributes nothing",
			bodies: []string{"mode: set\n", "mode: set\nx.go:1.1,2.2 1 1\n"},
			want:   "mode: set\nx.go:1.1,2.2 1 1\n",
		},
		{
			name:   "blank lines are skipped",
			bodies: []string{"\nmode: set\n\nx.go:1.1,2.2 1 1\n\n"},
			want:   "mode: set\nx.go:1.1,2.2 1 1\n",
		},
		{
			name: "output is sorted by file, then start, then end position",
			bodies: []string{
				"mode: set\ny.go:5.1,6.2 1 1\nx.go:10.1,11.2 1 0\nx.go:2.3,3.4 1 1\n",
				"mode: set\nx.go:2.3,3.4 1 0\nx.go:1.1,1.5 2 1\n",
			},
			want: "mode: set\nx.go:1.1,1.5 2 1\nx.go:2.3,3.4 1 1\nx.go:10.1,11.2 1 0\ny.go:5.1,6.2 1 1\n",
		},
		{
			name: "three profiles merge pairwise",
			bodies: []string{
				"mode: set\nx.go:1.1,2.2 1 0\n",
				"mode: set\ny.go:1.1,2.2 1 0\n",
				"mode: set\nx.go:1.1,2.2 1 1\nz.go:1.1,2.2 1 1\n",
			},
			want: "mode: set\nx.go:1.1,2.2 1 1\ny.go:1.1,2.2 1 0\nz.go:1.1,2.2 1 1\n",
		},
		{
			name:   "a file name may contain a colon",
			bodies: []string{"mode: set\nC:/x.go:1.1,2.2 1 1\n"},
			want:   "mode: set\nC:/x.go:1.1,2.2 1 1\n",
		},
		{
			name:    "a mode mismatch names both modes and both profiles",
			bodies:  []string{"mode: set\nx.go:1.1,2.2 1 1\n", "mode: count\ny.go:1.1,2.2 1 1\n"},
			wantErr: "b.out: mode count does not match a.out: mode set",
		},
		{
			name:    "a statement count mismatch names the block and both values",
			bodies:  []string{"mode: set\nx.go:1.1,2.2 1 1\n", "mode: set\nx.go:1.1,2.2 4 1\n"},
			wantErr: "b.out: block x.go:1.1,2.2 has 4 statements, a.out has 1",
		},
		{
			name:    "no inputs at all is an error",
			wantErr: "no input profiles",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := mergeProfiles(profileInputs(tc.bodies...)...)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(got))
		})
	}
}

// TestCoverMergeDeterministicOutput pins the merge to one byte sequence: the same
// inputs always produce the same profile, in either order, so a committed or
// compared profile is not at the mercy of map iteration.
func TestCoverMergeDeterministicOutput(t *testing.T) {
	bodies := []string{
		"mode: set\nz.go:1.1,2.2 1 0\na.go:9.1,9.9 4 1\n",
		"mode: set\nm.go:2.1,3.4 2 1\nz.go:1.1,2.2 1 1\n",
		"mode: set\na.go:9.1,9.9 4 0\nm.go:2.1,3.4 2 0\n",
	}

	forward, err := mergeProfiles(profileInputs(bodies...)...)
	require.NoError(t, err)

	reversed := profileInputs(bodies[len(bodies)-1], bodies[1], bodies[0])
	again, err := mergeProfiles(reversed...)
	require.NoError(t, err)

	assert.Equal(t, string(forward), string(again), "input order must not change the output")
	assert.Equal(t,
		"mode: set\na.go:9.1,9.9 4 1\nm.go:2.1,3.4 2 1\nz.go:1.1,2.2 1 1\n",
		string(forward),
	)
}

// TestCoverMergeParseErrors checks that every malformed profile line reports the
// profile it came from, the line it was on, and what was expected.
func TestCoverMergeParseErrors(t *testing.T) {
	tests := []struct {
		// name describes the malformed input.
		name string
		// body is the single input profile.
		body string
		// wantErrs are substrings the error must carry.
		wantErrs []string
	}{
		{
			name:     "a block line missing the trailing numbers",
			body:     "mode: set\nx.go:1.2,3.4 1\n",
			wantErrs: []string{"a.out: line 2", "want <file>:<line>.<col>,<line>.<col> <numStmt> <count>"},
		},
		{
			name:     "a block line with an extra field",
			body:     "mode: set\nx.go:1.2,3.4 1 0 extra\n",
			wantErrs: []string{"a.out: line 2", "want <file>:<line>.<col>,<line>.<col> <numStmt> <count>"},
		},
		{
			name:     "a statement count that is not a number",
			body:     "mode: set\nx.go:1.2,3.4 one 0\n",
			wantErrs: []string{"a.out: line 2", `numStmt "one" is not a number`},
		},
		{
			name:     "a start line that is not a number",
			body:     "mode: set\nx.go:a.2,3.4 1 0\n",
			wantErrs: []string{"a.out: line 2", `start line "a" is not a number`},
		},
		{
			name:     "a count that is not a number",
			body:     "mode: set\nx.go:1.2,3.4 1 1e3\n",
			wantErrs: []string{"a.out: line 2", `count "1e3" is not a number`},
		},
		{
			name:     "an end column that is not a number",
			body:     "mode: set\nx.go:1.2,3.b 1 0\n",
			wantErrs: []string{"a.out: line 2", `end column "b" is not a number`},
		},
		{
			name:     "a range without a comma",
			body:     "mode: set\nx.go:1.2 1 0\n",
			wantErrs: []string{"a.out: line 2", "want <startLine>.<startCol>,<endLine>.<endCol> after the colon"},
		},
		{
			name:     "a start position without a dot",
			body:     "mode: set\nx.go:12,3.4 1 0\n",
			wantErrs: []string{"a.out: line 2", "start position must be <line>.<column>"},
		},
		{
			name:     "an end position without a dot",
			body:     "mode: set\nx.go:1.2,34 1 0\n",
			wantErrs: []string{"a.out: line 2", "end position must be <line>.<column>"},
		},
		{
			name:     "a block line with no colon",
			body:     "mode: set\nx.go1.2,3.4 1 0\n",
			wantErrs: []string{"a.out: line 2", "want a file name before the colon"},
		},
		{
			name:     "a block line with an empty file name",
			body:     "mode: set\n:1.2,3.4 1 0\n",
			wantErrs: []string{"a.out: line 2", "want a file name before the colon"},
		},
		{
			name:     "a negative count",
			body:     "mode: set\nx.go:1.2,3.4 1 -1\n",
			wantErrs: []string{"a.out: line 2", "count must not be negative"},
		},
		{
			name:     "a negative statement count",
			body:     "mode: set\nx.go:1.2,3.4 -1 0\n",
			wantErrs: []string{"a.out: line 2", "numStmt must not be negative"},
		},
		{
			name:     "a profile that starts with a block line",
			body:     "x.go:1.2,3.4 1 0\n",
			wantErrs: []string{"a.out: line 1", `want "mode: set", "mode: count", or "mode: atomic"`},
		},
		{
			name:     "a mode the merge cannot interpret",
			body:     "mode: openstatements\nx.go:1.2,3.4 1 0\n",
			wantErrs: []string{"a.out: line 1", `want "mode: set", "mode: count", or "mode: atomic"`},
		},
		{
			name:     "a header naming no mode",
			body:     "mode:\nx.go:1.2,3.4 1 0\n",
			wantErrs: []string{"a.out: line 1", `want "mode: set", "mode: count", or "mode: atomic"`},
		},
		{
			name:     "an empty profile",
			body:     "",
			wantErrs: []string{"a.out: missing the mode header line"},
		},
		{
			name:     "a profile of blank lines only",
			body:     "\n\n",
			wantErrs: []string{"a.out: missing the mode header line"},
		},
		{
			name:     "the line number counts the blank lines",
			body:     "mode: set\n\n\nx.go:1.2,3.4 bogus 0\n",
			wantErrs: []string{"a.out: line 4", `numStmt "bogus" is not a number`},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := mergeProfiles(profileInputs(tc.body)...)
			require.Error(t, err)
			for _, want := range tc.wantErrs {
				assert.ErrorContains(t, err, want)
			}
		})
	}
}

// TestCoverMergeFiles exercises the command line over real files: the flags it
// requires, the profile it writes, and that a failed run never destroys the
// profile that was already there.
func TestCoverMergeFiles(t *testing.T) {
	t.Run("writes the merged profile and prints its path", func(t *testing.T) {
		dir := t.TempDir()
		a := writeProfile(t, filepath.Join(dir, "a.out"), "mode: set\nx.go:1.1,2.2 1 0\n")
		b := writeProfile(t, filepath.Join(dir, "b.out"), "mode: set\nx.go:1.1,2.2 1 1\ny.go:1.1,2.2 2 0\n")
		combined := filepath.Join(dir, "combined.out")

		var stdout bytes.Buffer
		require.NoError(t, run([]string{"-o", combined, a, b}, &stdout))
		assert.Equal(t, combined+"\n", stdout.String(), "the command names the profile it wrote")

		info, err := os.Stat(combined)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o644), info.Mode().Perm(), "the profile is readable like any other")

		data, err := os.ReadFile(combined)
		require.NoError(t, err)
		assert.Equal(t, "mode: set\nx.go:1.1,2.2 1 1\ny.go:1.1,2.2 2 0\n", string(data))

		// The output is a profile the same parser accepts, which is what makes it
		// usable with `go tool cover -func` and `-html`.
		roundTrip, err := parseProfile(combined, bytes.NewReader(data))
		require.NoError(t, err)
		assert.Equal(t, modeSet, roundTrip.mode)
		assert.Len(t, roundTrip.blocks, 2)

		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		assert.Len(t, entries, 3, "the temporary file must not survive the rename")
	})

	t.Run("replaces an existing profile", func(t *testing.T) {
		dir := t.TempDir()
		a := writeProfile(t, filepath.Join(dir, "a.out"), "mode: count\nx.go:1.1,2.2 1 2\n")
		combined := writeProfile(t, filepath.Join(dir, "combined.out"), "mode: count\nstale line\n")

		require.NoError(t, run([]string{"-o", combined, a}, io.Discard))
		data, err := os.ReadFile(combined)
		require.NoError(t, err)
		assert.Equal(t, "mode: count\nx.go:1.1,2.2 1 2\n", string(data))
	})

	t.Run("leaves the existing profile alone when the merge fails", func(t *testing.T) {
		dir := t.TempDir()
		a := writeProfile(t, filepath.Join(dir, "a.out"), "mode: set\nx.go:1.1,2.2 1 1\n")
		b := writeProfile(t, filepath.Join(dir, "b.out"), "mode: count\nx.go:1.1,2.2 1 1\n")
		combined := writeProfile(t, filepath.Join(dir, "combined.out"), "mode: set\nkept.go:1.1,2.2 1 1\n")

		err := run([]string{"-o", combined, a, b}, io.Discard)
		require.Error(t, err)
		assert.ErrorContains(t, err, "mode count does not match")

		data, err := os.ReadFile(combined)
		require.NoError(t, err)
		assert.Equal(t, "mode: set\nkept.go:1.1,2.2 1 1\n", string(data), "a failed run must not touch the target")

		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		assert.Len(t, entries, 3, "a failed run must not leave a temporary file behind")
	})

	t.Run("-h reports flag.ErrHelp so main exits successfully", func(t *testing.T) {
		assert.ErrorIs(t, run([]string{"-h"}, io.Discard), flag.ErrHelp)
	})

	tests := []struct {
		// name describes the rejected command line.
		name string
		// files are profiles written into a fresh temporary directory by name.
		files map[string]string
		// args builds the command line for that directory.
		args func(dir string) []string
		// wantErrs are substrings the failure must carry.
		wantErrs []string
	}{
		{
			name:     "-o is required",
			files:    map[string]string{"a.out": "mode: set\n"},
			args:     func(dir string) []string { return []string{filepath.Join(dir, "a.out")} },
			wantErrs: []string{"-o must name the profile to write"},
		},
		{
			name:     "-o must not be empty",
			files:    map[string]string{"a.out": "mode: set\n"},
			args:     func(dir string) []string { return []string{"-o", "", filepath.Join(dir, "a.out")} },
			wantErrs: []string{"-o must name the profile to write"},
		},
		{
			name:     "at least one input profile is required",
			args:     func(dir string) []string { return []string{"-o", filepath.Join(dir, "combined.out")} },
			wantErrs: []string{"at least one input profile is required"},
		},
		{
			name: "a missing input file is named",
			args: func(dir string) []string {
				return []string{"-o", filepath.Join(dir, "combined.out"), filepath.Join(dir, "absent.out")}
			},
			wantErrs: []string{"open", "absent.out"},
		},
		{
			name:  "-o in a directory that does not exist",
			files: map[string]string{"a.out": "mode: set\n"},
			args: func(dir string) []string {
				return []string{"-o", filepath.Join(dir, "absent", "combined.out"), filepath.Join(dir, "a.out")}
			},
			wantErrs: []string{"create a temporary file in"},
		},
		{
			name:  "a malformed input names its file and line",
			files: map[string]string{"a.out": "mode: set\nx.go:1.2,3.4 1\n"},
			args: func(dir string) []string {
				return []string{"-o", filepath.Join(dir, "combined.out"), filepath.Join(dir, "a.out")}
			},
			wantErrs: []string{"a.out: line 2", "want <file>:<line>.<col>,<line>.<col> <numStmt> <count>"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, body := range tc.files {
				writeProfile(t, filepath.Join(dir, name), body)
			}

			err := run(tc.args(dir), io.Discard)
			require.Error(t, err)
			for _, want := range tc.wantErrs {
				assert.ErrorContains(t, err, want)
			}
		})
	}
}

// writeProfile creates path with body and returns path.
func writeProfile(t *testing.T, path, body string) string {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
	return path
}
