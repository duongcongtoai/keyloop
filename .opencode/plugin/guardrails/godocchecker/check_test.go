package main

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func parseDoc(t *testing.T, src string) *ast.CommentGroup {
	t.Helper()

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "doc.go", src, parser.ParseComments)
	if err != nil {
		t.Fatalf("parsing fixture: %v", err)
	}
	for _, decl := range file.Decls {
		if fd, ok := decl.(*ast.FuncDecl); ok {
			return fd.Doc
		}
	}
	t.Fatal("fixture has no function declaration")
	return nil
}

func TestHasProseDoc(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want bool
	}{
		{"nil doc", "package p\nfunc A() {}\n", false},
		{"prose", "package p\n// A does things.\nfunc A() {}\n", true},
		{"directive only", "package p\n//go:noinline\nfunc A() {}\n", false},
		{"lint ignore only", "package p\n//lint:ignore U1000 keep\nfunc A() {}\n", false},
		{"build tag only", "package p\n//go:build linux\nfunc A() {}\n", false},
		{"directive then prose", "package p\n//go:noinline\n// A does things.\nfunc A() {}\n", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasProseDoc(parseDoc(t, tt.src)); got != tt.want {
				t.Errorf("hasProseDoc() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDocStartsWithAny(t *testing.T) {
	tests := []struct {
		name  string
		src   string
		names []string
		want  bool
	}{
		{"matches", "package p\n// CreateTask creates a task.\nfunc CreateTask() {}\n", []string{"CreateTask"}, true},
		{"matches with colon", "package p\n// CreateTask: creates a task.\nfunc CreateTask() {}\n", []string{"CreateTask"}, true},
		{"wrong prefix", "package p\n// Creates a task.\nfunc CreateTask() {}\n", []string{"CreateTask"}, false},
		{"second name", "package p\n// PairB pairs things.\nfunc PairB() {}\n", []string{"PairA", "PairB"}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := docStartsWithAny(parseDoc(t, tt.src), tt.names); got != tt.want {
				t.Errorf("docStartsWithAny() = %v, want %v", got, tt.want)
			}
		})
	}
}

func gitTest(t *testing.T, dir string, args ...string) {
	t.Helper()

	full := append([]string{"-c", "user.email=test@example.com", "-c", "user.name=Test"}, args...)
	cmd := exec.Command("git", full...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func writeTestFile(t *testing.T, dir, name, content string) {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newTestRepo(t *testing.T, base string) string {
	t.Helper()

	dir := t.TempDir()
	gitTest(t, dir, "init", "-b", "main")
	writeTestFile(t, dir, "demo.go", base)
	gitTest(t, dir, "add", "-A")
	gitTest(t, dir, "commit", "-m", "base")
	return dir
}

func runTestCheck(t *testing.T, dir string, exportedOnly bool) *Result {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	result, err := Run(ctx, Options{
		Repo:              dir,
		Base:              "HEAD",
		Head:              "WORKTREE",
		ExportedOnly:      exportedOnly,
		RequireNamePrefix: true,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return result
}

func violationsByName(result *Result) map[string]Violation {
	byName := make(map[string]Violation, len(result.Violations))
	for _, v := range result.Violations {
		byName[v.Name] = v
	}
	return byName
}

func requireSummary(t *testing.T, result *Result, declarations, documented, violations int) {
	t.Helper()

	if result.Summary.NewDeclarations != declarations {
		t.Errorf("new declarations = %d, want %d", result.Summary.NewDeclarations, declarations)
	}
	if result.Summary.Documented != documented {
		t.Errorf("documented = %d, want %d", result.Summary.Documented, documented)
	}
	if result.Summary.Violations != violations {
		t.Errorf("violations = %d, want %d: %+v", result.Summary.Violations, violations, result.Violations)
	}
}

func TestRunDetectsUndocumentedNewDeclarations(t *testing.T) {
	dir := newTestRepo(t, `package demo

// Version is the current version.
func Version() string { return "1" }
`)

	writeTestFile(t, dir, "demo.go", `package demo

// Version is the current version.
func Version() string { return "1" }

// Added does something useful.
func Added() {}

func undocumented() {}

// Docs for the wrong thing.
func Wrong() {}

// Documented is a documented type.
type Documented struct{}

type undocumentedType int
`)

	result := runTestCheck(t, dir, false)

	if result.Status != statusFailed {
		t.Fatalf("status = %q, want %q", result.Status, statusFailed)
	}
	requireSummary(t, result, 5, 2, 3)

	byName := violationsByName(result)
	for name, declaration := range map[string]string{
		"undocumented":     declFunc,
		"Wrong":            declFunc,
		"undocumentedType": declType,
	} {
		if got, ok := byName[name]; !ok {
			t.Errorf("missing violation for %q: %+v", name, result.Violations)
		} else if got.Declaration != declaration {
			t.Errorf("%q declaration = %q, want %q", name, got.Declaration, declaration)
		}
	}
}

func TestRunPassesWhenAllNewDeclarationsDocumented(t *testing.T) {
	dir := newTestRepo(t, "package demo\n")

	writeTestFile(t, dir, "demo.go", `package demo

// Create creates the thing.
func Create() {}

// Service handles things.
type Service struct{}

// Do performs the work.
func (s *Service) Do() {}
`)

	result := runTestCheck(t, dir, false)

	if result.Status != statusPassed {
		t.Fatalf("status = %q, want passed: %+v", result.Status, result.Violations)
	}
	requireSummary(t, result, 3, 3, 0)
}

func TestRunChecksUnexportedDeclarations(t *testing.T) {
	dir := newTestRepo(t, "package demo\n")

	writeTestFile(t, dir, "demo.go", `package demo

func hidden() {}

type hiddenType int
`)

	result := runTestCheck(t, dir, false)
	requireSummary(t, result, 2, 0, 2)

	byName := violationsByName(result)
	for name, declaration := range map[string]string{"hidden": declFunc, "hiddenType": declType} {
		if got, ok := byName[name]; !ok {
			t.Errorf("missing violation for unexported %q", name)
		} else if got.Declaration != declaration {
			t.Errorf("%q declaration = %q, want %q", name, got.Declaration, declaration)
		}
	}

	exportedOnly := runTestCheck(t, dir, true)
	if exportedOnly.Summary.NewDeclarations != 2 {
		t.Errorf("new declarations (exported-only) = %d, want 2", exportedOnly.Summary.NewDeclarations)
	}
	if exportedOnly.Summary.Violations != 0 {
		t.Errorf("violations (exported-only) = %d, want 0", exportedOnly.Summary.Violations)
	}
}

func TestRunChecksConstAndVarDeclarations(t *testing.T) {
	dir := newTestRepo(t, "package demo\n")

	writeTestFile(t, dir, "demo.go", `package demo

const undocumentedConst = 1

const (
	// DocumentedConst is documented.
	DocumentedConst = 2
	MissingConst    = 3
)

// PairA and PairB are documented together.
const PairA, PairB = 1, 2

var undocumentedVar int

var (
	// DocumentedVar is documented.
	DocumentedVar int
)
`)

	result := runTestCheck(t, dir, false)
	requireSummary(t, result, 7, 4, 3)

	byName := violationsByName(result)
	for name, declaration := range map[string]string{
		"undocumentedConst": declConst,
		"MissingConst":      declConst,
		"undocumentedVar":   declVar,
	} {
		if got, ok := byName[name]; !ok {
			t.Errorf("missing violation for %q: %+v", name, result.Violations)
		} else if got.Declaration != declaration {
			t.Errorf("%q declaration = %q, want %q", name, got.Declaration, declaration)
		}
	}
}

func TestRunChecksStructFields(t *testing.T) {
	dir := newTestRepo(t, "package demo\n")

	writeTestFile(t, dir, "demo.go", `package demo

// embedded is a marker.
type embedded struct{}

// config holds settings.
type config struct {
	// Timeout is documented.
	Timeout int
	retries int
	// A and B are counters.
	A, B int
	embedded
}
`)

	result := runTestCheck(t, dir, false)
	requireSummary(t, result, 7, 5, 2)

	byName := violationsByName(result)
	if got, ok := byName["retries"]; !ok {
		t.Errorf("missing violation for field retries: %+v", result.Violations)
	} else if got.Declaration != declField || got.Parent == nil || *got.Parent != "config" {
		t.Errorf("retries violation = %+v, want field of config", got)
	}

	if got, ok := byName["embedded"]; !ok {
		t.Errorf("missing violation for embedded field: %+v", result.Violations)
	} else if got.Declaration != declField || got.Parent == nil || *got.Parent != "config" {
		t.Errorf("embedded violation = %+v, want field of config", got)
	}

	for _, documented := range []string{"Timeout", "A", "B"} {
		if _, found := byName[documented]; found {
			t.Errorf("field %q should be documented, got violation", documented)
		}
	}

	exportedOnly := runTestCheck(t, dir, true)
	if exportedOnly.Summary.Violations != 0 {
		t.Errorf("violations (exported-only) = %d, want 0: %+v", exportedOnly.Summary.Violations, exportedOnly.Violations)
	}
}

func TestRunChecksInterfaceMethods(t *testing.T) {
	dir := newTestRepo(t, "package demo\n")

	writeTestFile(t, dir, "demo.go", `package demo

// Service does things.
type Service interface {
	// Create creates a thing.
	Create() error
	Delete() error
}
`)

	result := runTestCheck(t, dir, false)
	requireSummary(t, result, 3, 2, 1)

	byName := violationsByName(result)
	violation, ok := byName["Delete"]
	if !ok {
		t.Fatalf("missing violation for Delete: %+v", result.Violations)
	}
	if violation.Declaration != declInterfaceMethod || violation.Parent == nil || *violation.Parent != "Service" {
		t.Errorf("Delete violation = %+v, want interface method of Service", violation)
	}

	exportedOnly := runTestCheck(t, dir, true)
	if exportedOnly.Summary.Violations != 1 {
		t.Errorf("violations (exported-only) = %d, want 1 (Delete is exported)", exportedOnly.Summary.Violations)
	}
}

func TestRunTypeDocAttachment(t *testing.T) {
	dir := newTestRepo(t, "package demo\n")

	writeTestFile(t, dir, "demo.go", `package demo

// Single is documented at the declaration level.
type Single int

type (
	// Grouped is documented per spec.
	Grouped int
	Missing int
)
`)

	result := runTestCheck(t, dir, false)
	requireSummary(t, result, 3, 2, 1)

	if result.Violations[0].Name != "Missing" || result.Violations[0].Declaration != declType {
		t.Errorf("violation = %+v, want Missing type", result.Violations[0])
	}
}

func TestRunExcludesGeneratedFiles(t *testing.T) {
	dir := newTestRepo(t, "package demo\n")

	writeTestFile(t, dir, "api/task.pb.go", "package api\n\nfunc Generated() {}\n")
	writeTestFile(t, dir, "api/task.go", "package api\n\nfunc Handwritten() {}\n")

	result := runTestCheck(t, dir, false)
	if result.Summary.Violations != 1 {
		t.Fatalf("violations = %d, want 1: %+v", result.Summary.Violations, result.Violations)
	}
	if result.Violations[0].Name != "Handwritten" {
		t.Errorf("violation name = %q, want Handwritten", result.Violations[0].Name)
	}
}

func TestRunRejectsSameRevision(t *testing.T) {
	ctx := context.Background()
	if _, err := Run(ctx, Options{Repo: ".", Base: "HEAD", Head: "HEAD"}); err == nil {
		t.Fatal("expected an error for identical base and head revisions")
	}
}
