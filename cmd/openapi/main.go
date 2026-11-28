// Command openapi writes the scheduler's OpenAPI 3.1 document to a file without
// starting a server. `make openapi` runs it to refresh the committed
// openapi/openapi.json and `make openapi-check` runs it to a temporary path and
// diffs the result, so the checked-in document cannot drift from the routes.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/rs/zerolog"

	"github.com/duongcongtoai/helper/scheduler"
)

// main parses the flags, regenerates the OpenAPI document at the -out path, and
// prints that path on success. It exits 1 with the failure on stderr when the
// document cannot be encoded or written.
func main() {
	out := flag.String("out", "openapi/openapi.json", "output path")
	flag.Parse()

	if err := generate(*out); err != nil {
		fmt.Fprintf(os.Stderr, "openapi: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(*out)
}

// generate registers every scheduler operation and writes the document to path.
//
// The API comes from scheduler.NewConfig, the same configuration the HTTP
// server builds, so the committed document describes exactly what is served.
// scheduler.Register receives a nil service on purpose: it only closes over the
// service and never dereferences it while registering, and no handler runs here.
// Output is deterministic because encoding/json sorts map keys, so repeated
// runs over the same source are byte-identical.
func generate(path string) error {
	mux := http.NewServeMux()
	api := humago.New(mux, scheduler.NewConfig())
	scheduler.Register(api, nil, zerolog.Nop())

	data, err := json.MarshalIndent(api.OpenAPI(), "", "  ")
	if err != nil {
		return fmt.Errorf("encode OpenAPI document: %w", err)
	}
	// Trailing newline keeps the file diff-friendly and POSIX-text clean.
	data = append(data, '\n')

	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
