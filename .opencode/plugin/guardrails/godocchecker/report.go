package main

import (
	"encoding/json"
	"fmt"
	"io"
)

func writeJSON(w io.Writer, result *Result) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	return encoder.Encode(result)
}

func writeText(w io.Writer, result *Result) {
	base := shortRev(result.Base)
	head := shortRev(result.Head)

	if result.Status == statusPassed {
		fmt.Fprintf(w, "godocchecker: ok - %d/%d new declarations documented (base %s -> %s)\n",
			result.Summary.Documented, result.Summary.NewDeclarations, base, head)
		return
	}

	fmt.Fprintf(w, "godocchecker: %d violations in %d new declarations (base %s -> %s)\n",
		result.Summary.Violations, result.Summary.NewDeclarations, base, head)

	for _, v := range result.Violations {
		name := displayViolationName(v)
		fmt.Fprintf(w, "  %s:%d  %s  %s\n", v.File, v.Line, name, shortReason(v.Kind))
	}
}

func displayViolationName(v Violation) string {
	if v.Receiver != nil && *v.Receiver != "" {
		return "(" + *v.Receiver + ")." + v.Name
	}
	if v.Parent != nil && *v.Parent != "" {
		return *v.Parent + "." + v.Name
	}
	return v.Name
}

func shortReason(kind string) string {
	switch kind {
	case kindMissingGodoc:
		return "missing godoc"
	case kindMissingNamePrefix:
		return "doc must start with declaration name"
	default:
		return kind
	}
}

func shortRev(rev string) string {
	if rev == worktreeRev {
		return "worktree"
	}
	if rev == emptyTreeSHA {
		return "EMPTY"
	}
	if len(rev) > 7 {
		return rev[:7]
	}
	return rev
}
