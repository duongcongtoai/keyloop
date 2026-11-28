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
scheduler/
  huma.go         Huma config, NewConfig, NewMux, Register, error mapping
  huma_inputs.go  Huma input/output wrappers around scheduler/service DTOs
cmd/openapi/
  main.go         writes openapi/openapi.json without starting a server
openapi/
  openapi.json    generated, checked in
docs/
  api-spec-plan.md
```

Both files live in the root `scheduler` package; no new package directory is
created. The request and response types stay in `scheduler/service`: they are
not moved to a transport package, and the wrappers in
`scheduler/huma_inputs.go` reference them.

`cmd/server/main.go` switches from `scheduler.NewHandler(...)` +
`handler.RegisterRoutes(mux)` to `scheduler.NewMux(svc, logger)`.

`scheduler/handler.go` stays only while the Huma routes are brought to parity;
delete it in the same change once the HTTP-level tests pass. Do not keep two
active routers.

## Step-by-step

### 1. Add the dependency

```bash
go get github.com/danielgtaylor/huma/v2@v2.41.0
```

Verified in a scratch module: `github.com/danielgtaylor/huma/v2 v2.41.0`
resolves and its `go.mod` declares `go 1.26.10`. This repository is on Go
1.27.1, so the toolchain satisfies it.

### 2. Build the Huma mux

```go
// scheduler/huma.go
package scheduler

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

Every line above was run against v2.41.0 through the `humago` adapter on a
`net/http` server and behaves as written:

- `cfg.Info.Description` compiles because `huma.Config` embeds `*OpenAPI`.
- `cfg.CreateHooks = nil` removes the `$schema` property from response bodies;
  the verified body was exactly `{"id":"..."}`.
- `GET /openapi.json`, `/openapi.yaml`, `/openapi-3.0.json`,
  `/openapi-3.0.yaml`, `/docs`, and `/schemas/{name}` all return 200. The
  content types observed across them are `application/openapi+json`,
  `application/openapi+yaml`, `text/html`, and `application/json`.

Build the config in an exported `NewConfig()` function rather than inlining it
in `NewMux`, so `cmd/openapi` (Step 7) registers the very same configuration.

### 3. Register every route with typed input/output

Define the wrappers in `scheduler/huma_inputs.go` and the `huma.Register` calls
in `scheduler/huma.go`. Reuse the existing DTOs in `scheduler/service`; they
stay in `scheduler/service`, not moved to a transport package.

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
    Status       string `query:"status" required:"false" enum:"CONFIRMED,CANCELLED" doc:"CONFIRMED or CANCELLED"`
}

type availabilityInput struct {
    DealershipID  string    `query:"dealershipId" format:"uuid"`
    ServiceTypeID string    `query:"serviceTypeId" format:"uuid"`
    StartTime     time.Time `query:"startTime" doc:"RFC3339 start time"`
}
```

Status values are stored upper-case (`CONFIRMED` is set in
`scheduler/service/service.go`, `CANCELLED` in the store, which filters on the
raw column value), so the enum must match exactly; a lower-case enum would make
every legal filter fail validation.

`time.Time` query parameters, such as `availabilityInput.StartTime`, parse
RFC3339 and reject malformed input with 422 (verified). The `NewError` override
in Step 5 turns that into a 400 problem+json response.

Register all nine routes. Use `DefaultStatus: http.StatusCreated` for the
creation route.

Huma requires a unique `OperationID` per operation, so the two cancellation
routes need distinct values, for example `cancel-appointment` (PATCH) and
`cancel-appointment-post` (POST). Both use `DefaultStatus: http.StatusNoContent`
with an output type that has no `Body` field; a body on a 204 is discarded.
Verified: that combination returns 204 with no body and no content type.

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

Verified: `github.com/google/uuid.UUID` renders as `{"type":"string"}` with no
`format` unless the field carries `format:"uuid"`; with the tag it renders
`{"format":"uuid","type":"string"}`. So the tag is required on every transport
UUID field, and no `SchemaProvider` is needed.

### 5. Map domain errors

Keep the mapping in `scheduler/huma.go`, next to the registrations it serves.
Domain errors return the custom error type described in the contract decisions
below — never a `huma.Error*` helper: every helper calls `huma.NewError` (see
`error.go` in v2.41.0), so the validation override would flatten the body and
rewrite the business-rule `422`.

```go
func mapError(err error) error {
    switch {
    case errors.Is(err, model.ErrInvalidInput):
        return &legacyError{status: http.StatusBadRequest, Message: err.Error()}
    case errors.Is(err, model.ErrNotFound):
        return &legacyError{status: http.StatusNotFound, Message: err.Error()}
    case errors.Is(err, model.ErrConflict),
         errors.Is(err, model.ErrNoEligibleTechnician),
         errors.Is(err, model.ErrNoEligibleBay):
        return &legacyError{status: http.StatusConflict, Message: err.Error()}
    case errors.Is(err, model.ErrVehicleCustomerMismatch),
         errors.Is(err, model.ErrOutsideOperatingHours):
        return &legacyError{status: http.StatusUnprocessableEntity, Message: err.Error()}
    default:
        return &legacyError{status: http.StatusInternalServerError, Message: "internal server error"}
    }
}
```

#### Verified behaviour differences (huma v2.41.0)

| Request | Today | With Huma |
| --- | --- | --- |
| unknown body field | 400 `{"error":"invalid request body: json: unknown field \"extra\""}` | 400 problem+json, `errors[0].message = "unexpected property"` |
| duplicate JSON key | accepted, last value wins | 400 `{"error":"..."}` with the decoder message (see note) |
| wrong field type | 400 | 400 problem+json with `errors[0].location` |
| malformed query UUID | 400 `{"error":"invalid customerId parameter"}` | 400 problem+json, `location = "query.customerId"` |
| malformed path UUID | 400 `{"error":"invalid appointment uuid format"}` | 400 problem+json, `location = "path.id"` |

The table shows the contract after the override in this step, not raw Huma
output.
Raw v2.41.0: the unknown-field, wrong-type, and malformed-parameter failures
arrive with **422** from the schema validator; the duplicate-key and
malformed-JSON failures arrive with **400** from the decoder (`validateBody` in
`huma.go` sets 400 when the body cannot be parsed and 422 when it parses but
fails validation). The override rewrites the **422** arrivals to **400** and
keeps their problem+json body; arrivals that already carry **400** take the
legacy branch, so their per-field detail must be folded into the message or it
is lost.

Duplicate-key rejection stays a new failure mode regardless of the status code:
today duplicate keys are accepted with the last value winning, with Huma they
fail. If any client sends duplicated keys, that is a breaking change
independent of the error body.

#### Contract decisions (approved)

- **Domain errors keep the legacy body.** `{"error": "..."}` with
  `application/json`, returned by a custom error type implementing
  `GetStatus()`, `Error()`, and `ContentType(string) string`.
- **Validation errors return 400, not 422.** Override `huma.NewError`: when the
  incoming status is 422, return an error whose `GetStatus()` is 400 while
  keeping the problem+json body and its `errors[]` detail. The override never
  sees a domain error: in the v2.41.0 dispatch path (`huma.go`), an error a
  handler returns that implements `huma.StatusError` is written directly with
  `se.GetStatus()`, while validation and body decoding reach it through
  `WriteErr` → `NewErrorWithContext` → `NewError`. The 404, 409, and
  business-rule 422 statuses from `mapError` therefore survive unchanged: the
  rewrite is scoped by the call path, not by inspecting or filtering domain
  errors at runtime.
- **The document must advertise 400 for validation.** For operations that
  declare `Operation.Errors` and have path parameters or a request body, Huma
  appends a 422 response (plus 500) — see `huma.go` where `op.Errors` is
  expanded. Because validation is documented as 400, the post-registration
  rewrite must replace that appended 422 response with a 400 response carrying
  the problem+json body, and a test must assert no path exposes a 422 response.

#### The override

`huma.NewError` is a package-level `var`, so the assignment compiles, and
`WriteErr` re-reads the status from the returned value
(`status = err.GetStatus()`), which is what makes a rewritten validation error
actually answer 400. `huma.NewErrorWithContext` delegates to `NewError`, so
overriding `NewError` is enough:

```go
type legacyError struct {
    status  int
    Message string `json:"error"`
}

func (e *legacyError) Error() string             { return e.Message }
func (e *legacyError) GetStatus() int            { return e.status }
func (e *legacyError) ContentType(string) string { return "application/json" }

var defaultNewError = huma.NewError

func init() {
    huma.NewError = func(status int, msg string, errs ...error) huma.StatusError {
        if status != http.StatusUnprocessableEntity {
            // Domain errors, and the decode failures Huma already reports as
            // 400: the legacy body. Keep the decoder message, which is the
            // only detail these carry.
            return &legacyError{status: status, Message: legacyMessage(msg, errs)}
        }
        // Validation: Huma's problem+json model and errors[] detail, at 400.
        e := defaultNewError(status, msg, errs...)
        if m, ok := e.(*huma.ErrorModel); ok {
            m.Status = http.StatusBadRequest
            m.Title = http.StatusText(http.StatusBadRequest)
        }
        return e
    }
}

// legacyMessage folds the first field detail into the legacy message. Do not
// use ErrorDetail.Error() here: it appends the offending value, which for body
// decode errors is the whole request body.
func legacyMessage(msg string, errs []error) string {
    if len(errs) == 0 {
        return msg
    }
    if d, ok := errs[0].(*huma.ErrorDetail); ok {
        return msg + ": " + d.Message
    }
    return msg + ": " + errs[0].Error()
}
```

`legacyError` implements the optional `ContentType(string) string` method, which
is what makes it emit `application/json` instead of
`application/problem+json`; `huma.ErrorModel` already maps `application/json` to
`application/problem+json`, so the validation branch needs no extra handling.
Register the override before `Register` runs.

The validation body keeps the verified shape
`{"title","status","detail","errors":[{"message","location","value"}]}`, served
as `application/problem+json`; the override changes only `title` to
`Bad Request` and `status` to `400`.

Two consequences for the generated document, both from `defineErrors`:

- Every documented error response takes its schema and content type from
  `huma.NewError(0, "")`. Status `0` is not `422`, so the override makes the
  legacy `{"error": "..."}` body the documented error schema, and the
  problem+json model never reaches `components/schemas`.
- An operation that does not declare `Errors` gets a single `default` error
  response instead of per-status entries, so the document never shows the
  validation 400 on its own either.

The override alone cannot fix the document. Rewrite it after registration:

- Add a function to `cfg.OnAddOperation` in `NewConfig()`. `huma.Config` embeds
  `*huma.OpenAPI`, and the `OnAddOperation` hooks run after `defineErrors` has
  expanded `op.Errors`, so the hook edits `op.Responses`: remove the appended
  `422` entry and document `400` with the `application/problem+json` schema
  derived from `huma.ErrorModel`, keeping `application/json`
  `{"error": "..."}` responses for the domain statuses the handler returns.
- Keep `cfg.CreateHooks = nil` from Step 2; appending the hook after
  `DefaultConfig` still runs it, since it is stored on the embedded
  `*OpenAPI` pointer.
- `cmd/server` and `cmd/openapi` both build their API from
  `scheduler.NewConfig()` (Step 7), so the served and the committed document
  carry the same rewrite.

### 6. Switch the server

```go
handler := scheduler.NewMux(svc, logger)
server := &http.Server{
    Addr:         ":" + port,
    Handler:      handler,
    ReadTimeout:  15 * time.Second,
    WriteTimeout: 15 * time.Second,
    IdleTimeout:  60 * time.Second,
}
```

### 7. Add spec generation

Export one function from `scheduler/huma.go` that builds the `huma.Config`, and
call it from both `cmd/server` and `cmd/openapi`. If the two paths construct
their own configs, the committed document can drift from what the server
actually serves (e.g. a disabled `/docs` in production would never appear in the
spec).

`Register` must not dereference the service while registering operations; the
generator passes `nil` and relies on that.

`cmd/openapi/main.go` builds the same API without starting a server and writes
the spec:

```go
func main() {
    out := flag.String("out", "openapi/openapi.json", "output path")
    flag.Parse()

    mux := http.NewServeMux()
    api := humago.New(mux, scheduler.NewConfig())
    scheduler.Register(api, nil, zerolog.Nop())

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
is safe here. Keep `Register` free of side effects. `cmd/openapi` is a separate
`main` package: it imports `github.com/duongcongtoai/helper/scheduler` and calls
the exported `scheduler.NewConfig` and `scheduler.Register`. Verified:
`json.MarshalIndent(api.OpenAPI(), "", "  ")` succeeds on a registered document,
which is what `make openapi` writes.

Makefile:

```make
openapi:
	go run ./cmd/openapi -out openapi/openapi.json

openapi-check:
	go run ./cmd/openapi -out /tmp/keyloop-openapi.json
	diff -u openapi/openapi.json /tmp/keyloop-openapi.json
```

Commit `openapi/openapi.json`. Add `make openapi-check` to CI after `make test`.
Do not hand-edit the generated file.

### 8. Tests

Update `scheduler/handler_test.go`:

- `setupTestServer` builds `scheduler.NewMux(svc, zerolog.Nop())`.
- Keep the existing HTTP-level scenarios; they should still pass.
- Add:
  - `GET /openapi.json` returns 200 and valid JSON.
  - The document contains every path:
    `/appointments`, `/appointments/{id}`, `/appointments/{id}/cancel`,
    `/availability`, `/dealerships`, `/service-types`, `/health`.
  - The document contains the component schemas used by the API.
  - The `status` query parameter's enum in the document is `CONFIRMED`,
    `CANCELLED` — the stored upper-case values, nothing else.
  - `GET /docs` returns 200.
  - No path in the document exposes a `422` response; the validation failure is
    documented under `400` with the problem+json body.
- Point the malformed-input assertions in `scheduler/handler_test.go` and
  `cmd/harness` at the 400 bodies from Step 5; do not delete them.
- Add a test that `openapi/openapi.json` is current:
  `make openapi-check` in CI, or a Go test that regenerates and diffs.

### 9. Documentation

Update `AGENTS.md` and `README.md`:

- API spec is generated by Huma; do not edit `openapi/openapi.json`.
- `make openapi` regenerates; `make openapi-check` verifies.
- `/openapi.json`, `/openapi.yaml`, `/openapi-3.0.json`, `/openapi-3.0.yaml`,
  `/docs`, `/schemas/{name}` are served by Huma.
- Add `scheduler/huma.go` and `cmd/openapi` to the layout.
- Any route or DTO change requires `make openapi` and a committed spec update.

## Acceptance criteria

- `go build ./...` passes.
- `make test` passes.
- `make openapi-check` passes.
- `GET /openapi.json` returns OpenAPI 3.1 with all routes and schemas.
- `GET /openapi.yaml`, `/openapi-3.0.json`, `/openapi-3.0.yaml`, `/docs`, and
  `/schemas/{name}` return 200.
- Existing HTTP behavior is preserved, except the body differences documented in
  Step 5: validation failures answer `400` with a problem+json body, and
  duplicate JSON keys are rejected.
- Neither the served nor the committed document advertises a `422` validation
  response.
- No duplicate router: `cmd/server` uses only `scheduler.NewMux`.

## Risks and decisions

- **UUID schema (resolved)**: `uuid.UUID` renders as `{"type":"string"}` with no
  format. Add `format:"uuid"` to each transport field (verified: renders
  `{"format":"uuid","type":"string"}`); no schema provider is needed.
- **Validation status (decided)**: validation errors return 400, not Huma's
  default 422, to preserve the existing client contract. The `NewError`
  override rewrites the status; the generated document is rewritten to match.
  The override reaches validation only because handler-returned `StatusError`
  values are written directly with `se.GetStatus()` and bypass `huma.NewError`,
  so the 404, 409, and business-rule 422 from `mapError` keep their statuses.
- **Error body (decided)**: hybrid. Domain errors keep `{"error": "..."}` with
  `application/json`, via a custom error type implementing `GetStatus()`,
  `Error()`, and `ContentType(string) string`. Validation errors keep Huma's
  RFC 9457 `application/problem+json` body and its `errors[]` detail, at status
  400.
- **`$schema` property**: Huma adds it to responses by default; set
  `cfg.CreateHooks = nil` to preserve the existing wire body.
- **Docs exposure**: `/docs` is public; disable it in production or protect it
  if the API is not public.
- **Huma version**: pin v2.41.0 (or the current v2 release) and record it in
  `go.mod`.
- **Rollback**: keep `scheduler/handler.go` only while the Huma routes are being
  brought to parity; delete it in the same change once the HTTP-level tests
  pass. Do not leave an unused handler behind — git history is the rollback
  path.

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
for p in /openapi.json /openapi.yaml /openapi-3.0.json /openapi-3.0.yaml /docs; do
  curl -fsS -o /dev/null -w "$p %{http_code} %{content_type}\n" "localhost:8080$p"
done
```
