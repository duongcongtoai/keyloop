package main

import (
	"fmt"
	"regexp"
	"strings"
)

// glob is a minimal path glob supporting "*", "?" and "**".
// It intentionally keeps the surface small: we only need file path filtering.
type glob struct {
	pattern string
	re      *regexp.Regexp
}

func compileGlob(pattern string) (*glob, error) {
	normalized := normalizeGlobPattern(pattern)
	var b strings.Builder
	b.WriteString("^")

	for i := 0; i < len(normalized); i++ {
		switch c := normalized[i]; c {
		case '*':
			if i+1 < len(normalized) && normalized[i+1] == '*' {
				i++
				// "**/" matches zero or more directories.
				if i+1 < len(normalized) && normalized[i+1] == '/' {
					i++
					b.WriteString("(?:.*/)?")
					continue
				}
				b.WriteString(".*")
				continue
			}
			b.WriteString("[^/]*")
		case '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}

	b.WriteString("$")

	re, err := regexp.Compile(b.String())
	if err != nil {
		return nil, fmt.Errorf("invalid glob %q: %w", pattern, err)
	}

	return &glob{pattern: pattern, re: re}, nil
}

func normalizeGlobPattern(pattern string) string {
	p := strings.TrimSpace(pattern)
	p = strings.ReplaceAll(p, "\\", "/")
	return strings.TrimPrefix(p, "./")
}

func (g *glob) match(path string) bool {
	return g.re.MatchString(normalizeGlobPattern(path))
}

type globSet struct {
	globs []*glob
}

func newGlobSet(patterns []string) (*globSet, error) {
	set := &globSet{}
	for _, p := range patterns {
		if strings.TrimSpace(p) == "" {
			continue
		}
		g, err := compileGlob(p)
		if err != nil {
			return nil, err
		}
		set.globs = append(set.globs, g)
	}
	return set, nil
}

func (s *globSet) match(path string) bool {
	for _, g := range s.globs {
		if g.match(path) {
			return true
		}
	}
	return false
}
