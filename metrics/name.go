package metrics

// Name elements
type NameOpts struct {
	namespace string
	component string
	name      string
}

// Construct NameOpts using given name
// Valid characters are: a-z, A-Z, _, :, 0-9
// Numbers cannot be first character
// If not valid, this function will panic.
func Namespace(ns string) NameOpts {
	// Ensure that the given string complies with acceptable metrics names.
	// If not valid, this function will panic.
	validateMetricsString(ns)

	return NameOpts{
		namespace: ns,
	}
}

// Add component part to given name and return that.
// Valid characters are: a-z, A-Z, _, :, 0-9
// Numbers cannot be first character
// If not valid, this function will panic.
func (no NameOpts) Component(comp string) NameOpts {
	// Ensure that the given string complies with acceptable metrics names.
	// If not valid, this function will panic.
	validateMetricsString(comp)

	no.component = comp
	return no
}

// Add name part to given name and return that.
// Valid characters are: a-z, A-Z, _, :, 0-9
// Numbers cannot be first character
// If not valid, this function will panic.
func (no NameOpts) Name(name string) NameOpts {
	// Ensure that the given string complies with acceptable metrics names.
	// If not valid, this function will panic.
	validateMetricsString(name)

	no.name = name
	return no
}

// isMetricsByte reports whether b may appear in a metrics name element. Only the
// ASCII characters a-z, A-Z, 0-9, '_' and ':' are accepted. ASCII is deliberate:
// unicode.IsLetter and unicode.IsDigit also accept non-ASCII runes such as 'é'
// or the Arabic-Indic digit '١', which name validation outside Prometheus'
// UTF-8 mode rejects, moving the failure from init time to registration time
// with a different message.
func isMetricsByte(b byte) bool {
	return (b >= 'a' && b <= 'z') ||
		(b >= 'A' && b <= 'Z') ||
		(b >= '0' && b <= '9') ||
		b == '_' ||
		b == ':'
}

// validateMetricsString panics unless s is usable as a metrics name element: it
// must be non-empty, contain only the bytes accepted by isMetricsByte, and must
// not start with a digit. Panicking is intentional: an invalid name is a
// programming error that must surface where the name is written.
func validateMetricsString(s string) {
	if len(s) == 0 {
		panic("metrics string is empty")
	}

	if s[0] >= '0' && s[0] <= '9' {
		panic("metrics string cannot start with a number")
	}

	for i := 0; i < len(s); i++ {
		if !isMetricsByte(s[i]) {
			panic("metrics string contains invalid characters")
		}
	}
}
