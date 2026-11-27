package main

import "testing"

func TestGlobMatching(t *testing.T) {
	tests := []struct {
		pattern string
		path    string
		want    bool
	}{
		{"**/*.go", "a.go", true},
		{"**/*.go", "internal/service/task.go", true},
		{"**/*.go", "internal/service/task.ts", false},
		{"vendor/**", "vendor/github.com/x/y.go", true},
		{"vendor/**", "internal/vendor.go", false},
		{"**/*.pb.go", "api/v1/task.pb.go", true},
		{"**/*.pb.go", "api/v1/task.go", false},
		{"**/*_generated.go", "internal/generated/mocks_generated.go", true},
		{"internal/*.go", "internal/task.go", true},
		{"internal/*.go", "internal/db/task.go", false},
		{"internal/?.go", "internal/a.go", true},
		{"internal/?.go", "internal/ab.go", false},
	}

	for _, tt := range tests {
		g, err := compileGlob(tt.pattern)
		if err != nil {
			t.Fatalf("compileGlob(%q): %v", tt.pattern, err)
		}
		if got := g.match(tt.path); got != tt.want {
			t.Errorf("glob %q match %q = %v, want %v", tt.pattern, tt.path, got, tt.want)
		}
	}
}

func TestGlobSetMatch(t *testing.T) {
	set, err := newGlobSet([]string{"vendor/**", "**/*.pb.go"})
	if err != nil {
		t.Fatal(err)
	}

	if !set.match("vendor/x/y.go") {
		t.Error("expected vendor path to match")
	}
	if !set.match("api/task.pb.go") {
		t.Error("expected generated path to match")
	}
	if set.match("internal/task.go") {
		t.Error("did not expect regular file to match")
	}
}
