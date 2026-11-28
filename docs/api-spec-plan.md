# HTTP API spec integration plan

Status: proposed. This document is the implementation brief for the agent
working on this repository.

Goal: generate and publish an OpenAPI 3.1 specification directly from the Go
source of the keyloop HTTP API, keep the spec in sync with the handlers, and
serve interactive documentation.

## Current state

- `scheduler/handler.go` registers plain `net/http` handlers on
  `http.ServeMux`.
- `scheduler/service/request.go` and `scheduler/service/response.go` own the
  request/response types and their `json` tags; the service layer returns those
  types directly.
- `scheduler/model/` holds persistence entities and pure domain values, with no
  `json` tags.
- `cmd/server/main.go` builds the mux, applies migrations, seeds data, and
  starts `http.Server`.
- `scheduler/handler_test.go` exercises the API through `httptest.Server`.
- No OpenAPI/Swagger tooling is present.

Routes today:

```text
POST  /appointments
GET   /appointments/{id}
GET   /appointments
PATCH /appointments/{id}/cancel
POST  /appointments/{id}/cancel
GET   /availability
GET   /dealerships
GET   /service-types
GET   /health
```

## Decision

Use **Huma v2** with the **humago** adapter. Huma is code-first: the Go input
and output types are the API contract, and the OpenAPI 3.1 document is generated
from them.

Why:

- Works with the existing `http.ServeMux`; no router replacement.
- Generates OpenAPI 3.1 JSON/YAML and JSON Schema automatically.
- Serves interactive docs at `/docs`.
- Validates path, query, header, and body inputs.
- One source of truth: changing a DTO or handler changes the spec.

Rejected alternatives:

- `swaggo/swag`: annotations are a second description and drift from code.
- `oapi-codegen`: spec-first; the spec is manual, not generated from source.
- Huma spec-builder-only: keeps old handlers but requires manual operation
  metadata. Use only if changing handler signatures is not acceptable.

## Target layout

```text
scheduler/httpapi/
  api.go          NewMux, Huma config, error model
  routes.go       huma.Register calls for every route
  inputs.go       Huma input/output wrappers around scheduler/service DTOs
  errors.go       domain error -> Huma status error
cmd/openapi/
  main.go         writes api/openapi.json without starting a server
api/
  openapi.json    generated, checked in
docs/
  api-spec-plan.md
```

`cmd/server/main.go` switches from `scheduler.NewHandler(...)` +
`handler.RegisterRoutes(mux)` to `httpapi.NewMux(svc, logger)`.

Keep `scheduler/handler.go` until the Huma routes pass the existing tests; then
remove it or keep it as an unused compatibility shim. Do not keep two active
routers.

## Step-by-step

### 1. Add the dependency

```bash
go get github.com/danielgtaylor/huma/v2@v2.41.0
```

Huma v2 requires Go 1.26+; this repository is on Go 1.27.1.

### 2. Build the Huma mux

```go
// scheduler/httpapi/api.go
package httpapi

import (
    "net/http"

    "github.com/danielgtaylor/huma/v2"
    "github.com/danielgtaylor/huma/v2/adapters/humago"
    "github.com/duongcongtoai/helper/scheduler/service"
    "github.com/rs/zerolog"
)

func NewMux(svc *service.Booking, logger zerolog.Logger) http.Handler {
    mux := http.NewServeMux()
    cfg := huma.DefaultConfig("Keyloop Scheduler API", "1.0.0")
    cfg.Info.Description = "Resource-constrained service appointment scheduling"
    // Keep response bodies free of Huma's automatic "$schema" link.
    cfg.CreateHooks = nil
    api := humago.New(mux, cfg)
    Register(api, svc, logger)
    return mux
}
```

### 3. Register every route with typed input/output

Create `inputs.go` and `routes.go`. Reuse the existing `scheduler/service` DTOs.

```go
type createAppointmentInput struct {
    Body service.CreateAppointmentRequest
}

type createAppointmentOutput struct {
    Body service.AppointmentResponse
}

huma.Register(api, huma.Operation{
    OperationID:   "create-appointment",
    Method:        http.MethodPost,
    Path:          "/appointments",
    Summary:       "Create an appointment",
    Tags:          []string{"appointments"},
    DefaultStatus: http.StatusCreated,
}, func(ctx context.Context, in *createAppointmentInput) (*createAppointmentOutput, error) {
    view, err := svc.CreateAppointment(ctx, in.Body)
    if err != nil {
        return nil, mapError(err)
    }
    return &createAppointmentOutput{Body: *view}, nil
})
```

Path and query inputs:

```go
type getAppointmentInput struct {
    ID string `path:"id" format:"uuid" doc:"Appointment ID"`
}

type listAppointmentsInput struct {
    CustomerID   string `query:"customerId" format:"uuid" required:"false"`
    DealershipID string `query:"dealershipId" format:"uuid" required:"false"`
    Status       string `query:"status" required:"false" enum:"pending,confirmed,cancelled"`
}

type availabilityInput struct {
    DealershipID  string    `query:"dealershipId" format:"uuid"`
    ServiceTypeID string    `query:"serviceTypeId" format:"uuid"`
    StartTime     time.Time `query:"startTime" doc:"RFC3339 start time"`
}
```

Register all nine routes. Use `DefaultStatus: http.StatusNoContent` for
cancellation and `http.StatusCreated` for creation.

### 4. Annotate the DTOs

Add Huma tags to `scheduler/service` request and response fields:

```go
CustomerID    uuid.UUID `json:"customerId" format:"uuid" doc:"Customer requesting the service"`
VehicleID     uuid.UUID `json:"vehicleId" format:"uuid" doc:"Customer vehicle"`
DealershipID  uuid.UUID `json:"dealershipId" format:"uuid" doc:"Target dealership"`
ServiceTypeID uuid.UUID `json:"serviceTypeId" format:"uuid" doc:"Requested service type"`
StartTime     time.Time `json:"startTime" doc:"Requested start time"`
```

Use `doc`, `format`, `example`, `enum`, `minLength`, `maxLength`, and `pattern`
where they clarify the contract. Keep the existing `json` tags unchanged: they
are the wire contract.

Verify that `github.com/google/uuid.UUID` renders as a string with
`format: uuid`. If it renders as an object or array, change the transport field
to `string` with `format:"uuid"` and parse it in the handler, or register a Huma
`SchemaProvider` for `uuid.UUID`.

### 5. Map domain errors

Create `errors.go`:

```go
func mapError(err error) error {
    switch {
    case errors.Is(err, model.ErrInvalidInput):
        return huma.Error400BadRequest(err.Error())
    case errors.Is(err, model.ErrNotFound):
        return huma.Error404NotFound(err.Error())
    case errors.Is(err, model.ErrConflict),
         errors.Is(err, model.ErrNoEligibleTechnician),
         errors.Is(err, model.ErrNoEligibleBay):
        return huma.Error409Conflict(err.Error())
    case errors.Is(err, model.ErrVehicleCustomerMismatch),
         errors.Is(err, model.ErrOutsideOperatingHours):
        return huma.Error422UnprocessableEntity(err.Error())
    default:
        return huma.Error500InternalServerError("internal server error")
    }
}
```

Huma returns RFC 9457 `application/problem+json` by default and uses **422** for
validation errors. If the existing `{"error": "..."}` body and
`application/json` content type are part of the contract, override
`huma.NewError` before registering operations:

```go
type legacyError struct {
    status  int
    Message string `json:"error"`
}

func (e *legacyError) Error() string            { return e.Message }
func (e *legacyError) GetStatus() int           { return e.status }
func (e *legacyError) ContentType(string) string { return "application/json" }

func init() {
    huma.NewError = func(status int, msg string, _ ...error) huma.StatusError {
        return &legacyError{status: status, Message: msg}
    }
}
```

If the existing tests require `400` for malformed JSON, either keep Huma's
validation mapping and update the tests to the documented 422, or add a
validation-error mapper that rewrites only validation errors. Do not rewrite
domain `422` errors indiscriminately.

### 6. Switch the server

```go
handler := httpapi.NewMux(svc, logger)
server := &http.Server{
    Addr:         ":" + port,
    Handler:      handler,
    ReadTimeout:  15 * time.Second,
    WriteTimeout: 15 * time.Second,
    IdleTimeout:  60 * time.Second,
}
```

### 7. Add spec generation

`cmd/openapi/main.go` builds the same API without starting a server and writes
the spec:

```go
func main() {
    out := flag.String("out", "api/openapi.json", "output path")
    flag.Parse()

    mux := http.NewServeMux()
    api := humago.New(mux, huma.DefaultConfig("Keyloop Scheduler API", "1.0.0"))
    httpapi.Register(api, nil, zerolog.Nop())

    data, err := json.MarshalIndent(api.OpenAPI(), "", "  ")
    if err != nil {
        log.Fatal(err)
    }
    if err := os.WriteFile(*out, data, 0o644); err != nil {
        log.Fatal(err)
    }
}
```

The handler closures must not be invoked during registration, so a nil service
is safe here. Keep `Register` free of side effects.

Makefile:

```make
openapi:
	go run ./cmd/openapi -out api/openapi.json

openapi-check:
	go run ./cmd/openapi -out /tmp/keyloop-openapi.json
	diff -u api/openapi.json /tmp/keyloop-openapi.json
```

Commit `api/openapi.json`. Add `make openapi-check` to CI after `make test`.
Do not hand-edit the generated file.

### 8. Tests

Update `scheduler/handler_test.go`:

- `setupTestServer` builds `httpapi.NewMux(svc, zerolog.Nop())`.
- Keep the existing HTTP-level scenarios; they should still pass.
- Add:
  - `GET /openapi.json` returns 200 and valid JSON.
  - The document contains every path:
    `/appointments`, `/appointments/{id}`, `/appointments/{id}/cancel`,
    `/availability`, `/dealerships`, `/service-types`, `/health`.
  - The document contains the component schemas used by the API.
  - `GET /docs` returns 200.
- Add a test that `api/openapi.json` is current:
  `make openapi-check` in CI, or a Go test that regenerates and diffs.

### 9. Documentation

Update `AGENTS.md` and `README.md`:

- API spec is generated by Huma; do not edit `api/openapi.json`.
- `make openapi` regenerates; `make openapi-check` verifies.
- `/openapi.json`, `/openapi.yaml`, `/openapi-3.0.json`, `/openapi-3.0.yaml`,
  `/docs`, `/schemas/{name}` are served by Huma.
- Add `scheduler/httpapi` and `cmd/openapi` to the layout.
- Any route or DTO change requires `make openapi` and a committed spec update.

## Acceptance criteria

- `go build ./...` passes.
- `make test` passes.
- `make openapi-check` passes.
- `GET /openapi.json` returns OpenAPI 3.1 with all routes and schemas.
- `GET /openapi.yaml`, `/openapi-3.0.json`, `/openapi-3.0.yaml` return 200.
- `GET /docs` returns 200.
- Existing HTTP behavior is preserved, except documented validation changes.
- No duplicate router: `cmd/server` uses only `httpapi.NewMux`.

## Risks and decisions

- **UUID schema**: verify `uuid.UUID` renders as `string`/`format: uuid`; if not,
  use string transport fields or a Huma schema provider.
- **Validation status**: Huma uses 422; current validation uses 400. Decide
  before changing tests. Prefer 422 as the Huma/OpenAPI standard unless the
  client contract requires 400.
- **Error body**: Huma defaults to `application/problem+json`; override
  `huma.NewError` if `{"error": "..."}` must stay.
- **`$schema` property**: Huma adds it to responses by default; set
  `cfg.CreateHooks = nil` to preserve the existing wire body.
- **Docs exposure**: `/docs` is public; disable it in production or protect it
  if the API is not public.
- **Huma version**: pin v2.41.0 (or the current v2 release) and record it in
  `go.mod`.
- **Rollback**: keep `scheduler/handler.go` until the Huma tests pass; then
  remove it in a separate commit. If Huma blocks, fall back to `swag` annotations
  or the Huma spec-builder-only approach.

## Verification commands

```bash
go get github.com/danielgtaylor/huma/v2@v2.41.0
make check
make test
make openapi
make openapi-check
go run ./cmd/server
curl -fsS localhost:8080/openapi.json | jq '.openapi, .paths | keys'
curl -fsS localhost:8080/docs >/dev/null
```
