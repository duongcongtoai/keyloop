package metrics

import (
	"strings"
	"unicode"
)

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

func validateMetricsString(s string) {
	if len(s) == 0 {
		panic("metrics string is empty")
	}

	if s[0] >= '0' && s[0] <= '9' {
		panic("metrics string cannot start with a number")
	}

	if strings.ContainsFunc(s, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == ':')
	}) {
		panic("metrics string contains invalid characters")
	}
}
