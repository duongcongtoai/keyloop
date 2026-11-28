package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGenerate covers the generator's file contract: it writes the document to
// arbitrary paths (creating parent directories), terminates it with a newline,
// emits OpenAPI 3.1 declaring the nine registered operations and no 422
// response, and produces byte-identical output for the same input so
// `make openapi-check` only ever reports real route changes.
func TestGenerate(t *testing.T) {
	tests := []struct {
		// name describes the output path layout under test.
		name string
		// rel is the output path relative to a fresh temporary directory.
		rel string
	}{
		{"file in an existing directory", "openapi.json"},
		{"missing parent directories are created", "nested/deeper/openapi.json"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tc.rel)
			require.NoError(t, generate(path))

			data, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.True(t, bytes.HasSuffix(data, []byte("\n")), "the file must end with a newline")

			var doc map[string]any
			require.NoError(t, json.Unmarshal(data, &doc), "output must be valid JSON")
			assert.Equal(t, "3.1.0", doc["openapi"])

			paths, ok := doc["paths"].(map[string]any)
			require.True(t, ok, "the document must contain a paths object")
			assert.Equal(t, 9, countOperations(t, paths), "the document must declare nine operations")
			assert.False(t, hasStatus(paths, "422"), "validation is documented as 400, never 422")

			repeat := filepath.Join(t.TempDir(), tc.rel)
			require.NoError(t, generate(repeat))
			again, err := os.ReadFile(repeat)
			require.NoError(t, err)
			assert.Equal(t, data, again, "repeat runs must be byte-identical")
		})
	}
}

// countOperations returns how many HTTP methods the document registers.
func countOperations(t *testing.T, paths map[string]any) int {
	t.Helper()
	total := 0
	for path, item := range paths {
		operations, ok := item.(map[string]any)
		require.True(t, ok, "%s must be a path item object", path)
		total += len(operations)
	}
	return total
}

// hasStatus reports whether any JSON object nested under node carries key.
func hasStatus(node any, key string) bool {
	switch value := node.(type) {
	case map[string]any:
		for child, childValue := range value {
			if child == key {
				return true
			}
			if hasStatus(childValue, key) {
				return true
			}
		}
	case []any:
		for _, child := range value {
			if hasStatus(child, key) {
				return true
			}
		}
	}
	return false
}
