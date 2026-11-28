package metrics

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// assertPanics runs fn and requires it to panic with a message containing want.
// The offending input is named in every failure message, so a failing row says
// which string did not panic, or panicked for the wrong reason, rather than
// hiding that behind a bare "expected a panic" assertion.
func assertPanics(t *testing.T, input, want string, fn func()) {
	t.Helper()
	defer func() {
		t.Helper()
		recovered := recover()
		if recovered == nil {
			t.Fatalf("input %q: want a panic containing %q, got no panic", input, want)
		}
		msg, ok := recovered.(string)
		if !ok {
			msg = fmt.Sprintf("%v", recovered)
		}
		if !strings.Contains(msg, want) {
			t.Fatalf("input %q: want a panic containing %q, got %q", input, want, msg)
		}
	}()
	fn()
}

// TestValidateMetricsStringValid covers the name elements that must be accepted.
// A panic fails the subtest, whose name is the input under test. Each case also
// asserts the NameOpts the builder returns, not just the absence of a panic.
func TestValidateMetricsStringValid(t *testing.T) {
	tests := []struct {
		s string
	}{
		{s: "a"},
		{s: "a_b"},
		{s: "a:b:1"},
		{s: "Namespace_Component_name"},
		{s: "a1_2:3"},
		{s: "HTTP2Server"},
	}

	for _, tt := range tests {
		t.Run(tt.s, func(t *testing.T) {
			got := Namespace(tt.s)
			assert.Equal(t, NameOpts{namespace: tt.s}, got, "Namespace(%q) must keep the validated element", tt.s)

			got = NameOpts{}.Component(tt.s)
			assert.Equal(t, NameOpts{component: tt.s}, got, "Component(%q) must keep the validated element", tt.s)

			got = NameOpts{}.Name(tt.s)
			assert.Equal(t, NameOpts{name: tt.s}, got, "Name(%q) must keep the validated element", tt.s)
		})
	}
}

// TestValidateMetricsStringInvalid covers the inputs that must panic, and pins
// which check rejects each of them by asserting the panic message. The panic is
// the documented contract for an invalid name: it is a programming error that
// must surface at init time.
func TestValidateMetricsStringInvalid(t *testing.T) {
	const (
		// wantEmpty is the panic message for an empty name element.
		wantEmpty = "metrics string is empty"

		// wantNumber is the panic message for an element that starts with a digit.
		wantNumber = "metrics string cannot start with a number"

		// wantChars is the panic message for an element with a disallowed byte.
		wantChars = "metrics string contains invalid characters"
	)

	tests := []struct {
		name      string
		s         string
		wantPanic string
	}{
		{name: "empty", s: "", wantPanic: wantEmpty},
		{name: "leading_digit", s: "1abc", wantPanic: wantNumber},
		{name: "hyphen", s: "a-b", wantPanic: wantChars},
		{name: "dot", s: "a.b", wantPanic: wantChars},
		{name: "space", s: "a b", wantPanic: wantChars},
		{name: "accented", s: "métric", wantPanic: wantChars},
		{name: "newline", s: "a\nb", wantPanic: wantChars},
		{name: "single_invalid_byte", s: "-", wantPanic: wantChars},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertPanics(t, tt.s, tt.wantPanic, func() { _ = Namespace(tt.s) })
			assertPanics(t, tt.s, tt.wantPanic, func() { _ = NameOpts{}.Component(tt.s) })
			assertPanics(t, tt.s, tt.wantPanic, func() { _ = NameOpts{}.Name(tt.s) })
		})
	}
}

// TestValidateMetricsStringRejectsNonASCII pins the defect the coverage analysis
// found. The validator used to rely on unicode.IsLetter and unicode.IsDigit, so
// every input below passed validation and only failed later, in the Prometheus
// registry, with a different message. The non-ASCII-digit rows also show the
// first-character check could not see a multi-byte rune, because it inspects
// s[0] as a byte.
func TestValidateMetricsStringRejectsNonASCII(t *testing.T) {
	// wantPanic is the single message every non-ASCII input below must produce.
	const wantPanic = "metrics string contains invalid characters"

	tests := []struct {
		name string
		s    string
	}{
		{name: "accented_letter", s: "métric"},
		{name: "combining_accent", s: "cafe\u0301"},
		{name: "greek_letter", s: "a\u03a9b"},
		{name: "cyrillic_lookalike_a", s: "\u0430_pp"},
		{name: "arabic_indic_digit_first", s: "\u0661abc"},
		{name: "arabic_indic_digit_later", s: "a\u0661bc"},
		{name: "non_breaking_space", s: "a\u00a0b"},
		{name: "emoji", s: "a\U0001F600b"},
		{name: "invalid_utf8_byte", s: "a\xffb"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertPanics(t, tt.s, wantPanic, func() { validateMetricsString(tt.s) })
		})
	}
}

// TestIsMetricsByte covers the ASCII allow-list directly, including the bytes the
// previous unicode-based implementation accepted.
func TestIsMetricsByte(t *testing.T) {
	tests := []struct {
		name string
		b    byte
		want bool
	}{
		{name: "lowercase", b: 'a', want: true},
		{name: "uppercase", b: 'Z', want: true},
		{name: "zero", b: '0', want: true},
		{name: "nine", b: '9', want: true},
		{name: "underscore", b: '_', want: true},
		{name: "colon", b: ':', want: true},
		{name: "hyphen", b: '-', want: false},
		{name: "dot", b: '.', want: false},
		{name: "space", b: ' ', want: false},
		{name: "newline", b: '\n', want: false},
		{name: "slash", b: '/', want: false},
		{name: "non_ascii_low", b: 0x80, want: false},
		{name: "non_ascii_high", b: 0xff, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isMetricsByte(tt.b), "isMetricsByte(%d)", tt.b)
		})
	}
}

// TestNameOptsComposition proves that a valid composed name keeps every element
// it validated, and that an invalid element is rejected by the stage that
// receives it.
func TestNameOptsComposition(t *testing.T) {
	t.Run("valid_composed_name", func(t *testing.T) {
		got := Namespace("app").Component("queue").Name("jobs_total")
		assert.Equal(t, NameOpts{namespace: "app", component: "queue", name: "jobs_total"}, got)
	})

	t.Run("invalid_component", func(t *testing.T) {
		assertPanics(t, "queue-name", "metrics string contains invalid characters", func() {
			_ = Namespace("app").Component("queue-name")
		})
	})

	t.Run("invalid_name", func(t *testing.T) {
		assertPanics(t, "1jobs", "metrics string cannot start with a number", func() {
			_ = Namespace("app").Component("queue").Name("1jobs")
		})
	})

	t.Run("non_ascii_component", func(t *testing.T) {
		assertPanics(t, "qu\u00e9ue", "metrics string contains invalid characters", func() {
			_ = Namespace("app").Component("qu\u00e9ue")
		})
	})
}
