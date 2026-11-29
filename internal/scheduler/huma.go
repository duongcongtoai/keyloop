package scheduler

import (
	"context"
	"errors"
	"net/http"
	"sync"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
	"github.com/duongcongtoai/keyloop/internal/scheduler/model"
	"github.com/duongcongtoai/keyloop/internal/scheduler/service"
	"github.com/duongcongtoai/keyloop/tracing"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/rs/zerolog"
)

// defaultNewError captures huma.NewError before installErrorHandling replaces
// it. The override calls through to the original to build Huma's RFC 9457
// problem+json validation model, then rewrites its status to 400.
var defaultNewError = huma.NewError

// errorInstallOnce makes installErrorHandling idempotent: NewConfig runs on
// every server boot and generator run, but the override is installed only
// once and never wraps an already-overridden huma.NewError.
var errorInstallOnce sync.Once

// legacyError is the domain error body: {"error": "..."} served with
// Content-Type application/json. It implements huma.StatusError, so a handler
// that returns it is written directly at its GetStatus value and never passes
// through huma.NewError. Message is exported and tagged "error" so
// encoding/json produces the legacy wire shape and Huma's schema registry
// documents it as the error response schema.
type legacyError struct {
	// status is the HTTP status code served with the error body.
	status int
	// Message is the human-readable error, serialised as {"error": "..."}.
	Message string `json:"error"`
}

// Error returns the error message and satisfies the error interface.
func (e *legacyError) Error() string { return e.Message }

// GetStatus returns the HTTP status code and satisfies huma.StatusError.
func (e *legacyError) GetStatus() int { return e.status }

// ContentType forces application/json instead of the application/problem+json
// content type Huma would otherwise negotiate for error bodies.
func (e *legacyError) ContentType(string) string { return "application/json" }

// legacyMessage folds the first error detail's message into msg. Do not use
// ErrorDetail.Error() here: it appends the offending value, which for
// body-decode failures is the whole request body.
func legacyMessage(msg string, errs []error) string {
	if len(errs) == 0 {
		return msg
	}
	if d, ok := errs[0].(*huma.ErrorDetail); ok {
		return msg + ": " + d.Message
	}
	return msg + ": " + errs[0].Error()
}

// installErrorHandling overrides huma.NewError once, translating Huma's 422
// validation errors into a 400 with the problem+json model preserved (title
// and status are rewritten; the errors[] detail stays). Every other status,
// including body-decode failures that Huma already reports as 400, is served
// as the legacy {"error": "..."} application/json body. NewConfig calls it so
// the HTTP server and any future generator share one contract. The override
// never sees a domain error from mapError: handler-returned StatusError values
// are written directly with GetStatus and bypass huma.NewError, so the 404,
// 409, and business-rule 422 responses survive unchanged.
func installErrorHandling() {
	errorInstallOnce.Do(func() {
		huma.NewError = func(status int, msg string, errs ...error) huma.StatusError {
			if status != http.StatusUnprocessableEntity {
				return &legacyError{status: status, Message: legacyMessage(msg, errs)}
			}
			e := defaultNewError(status, msg, errs...)
			if m, ok := e.(*huma.ErrorModel); ok {
				m.Status = http.StatusBadRequest
				m.Title = http.StatusText(http.StatusBadRequest)
			}
			return e
		}
	})
}

// mapError converts a domain error into a StatusError without inspecting
// error text. Unknown errors collapse to a 500 with a fixed message so
// internal details never leak to clients.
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
		// Business-rule rejections deliberately stay 422. They reach the
		// client untouched because mapError returns a StatusError that
		// bypasses the huma.NewError override.
		return &legacyError{status: http.StatusUnprocessableEntity, Message: err.Error()}
	default:
		return &legacyError{status: http.StatusInternalServerError, Message: "internal server error"}
	}
}

// fail logs a domain error and converts it to a StatusError for Huma.
//
// Huma writes whatever a handler returns and never logs it, so this is the only
// place a domain error is recorded. It restores the log line the deleted
// net/http handler emitted from handleError. operation is the Huma OperationID
// of the failing route, so the log line identifies the endpoint while func
// identifies the function. ctx is the request context: tracing.WithTrace adds
// trace_id and span_id to the line when the request carries a span, and leaves
// them out when it does not. Huma's validation failures never reach a handler, so
// they stay unlogged, exactly as before the migration.
func fail(ctx context.Context, logger zerolog.Logger, operation string, err error) error {
	log := tracing.WithTrace(ctx, logger).With().
		Str("func", "fail").
		Str("operation", operation).
		Logger()
	log.Error().Err(err).Msg("request failed")
	return mapError(err)
}

// NewConfig returns the Huma configuration shared by the HTTP server and the
// OpenAPI generator. It installs the error-handling override, sets the API
// title, version, and description, and clears CreateHooks so response bodies
// are not augmented with a "$schema" property. The default /openapi, /docs,
// and /schemas routes stay enabled.
func NewConfig() huma.Config {
	installErrorHandling()
	cfg := huma.DefaultConfig("Keyloop Scheduler API", "1.0.0")
	cfg.Info.Description = "Resource-constrained service appointment scheduling"
	// Keep response bodies free of Huma's automatic "$schema" link.
	cfg.CreateHooks = nil
	return cfg
}

// healthOutput is the Huma output wrapper for GET /health. Huma names the
// generated JSON schema after the Body field's type, so the response schema is
// served at /schemas/HealthBody.
type healthOutput struct {
	// Body is the JSON response body served for GET /health.
	Body healthBody
}

// healthBody is the response body of GET /health.
type healthBody struct {
	// Status reports service health; it is always "ok" when the handler runs.
	Status string `json:"status"`
}

// NewMux builds the single application router. Every scheduler route, the
// OpenAPI document, and the docs UI are served by Huma on top of one
// http.ServeMux.
//
// /metrics is registered directly on the mux as a plain net/http route, so it
// never becomes a Huma operation and the generated OpenAPI document does not
// advertise it. The server span wraps the in-flight gauge, which wraps the mux,
// so one span covers the gauge, the RED metrics, and the handler. The RED
// metrics and the span annotation wrap only Huma operations and are installed
// before Register, because Huma reads the middleware stack when an operation is
// registered.
//
// tracing.Setup must have run before NewMux is called. That is a deliberate
// convention rather than a technical mandate: otelhttp holds the delegating
// global propagator and resolves the tracer provider per request, so a mux built
// earlier would still extract an inbound trace context once Setup runs. Keeping
// the order fixed is what makes the rule checkable, that nothing in the process
// builds a handler before the provider is installed.
func NewMux(svc *service.Booking, logger zerolog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	api := humago.New(mux, NewConfig())
	api.UseMiddleware(redMiddleware())
	api.UseMiddleware(tracingMiddleware())
	Register(api, svc, logger)
	return tracing.Middleware(inFlightMiddleware(mux))
}

// Register installs every scheduler operation on api: the health probe,
// appointment create/read/list/cancel, availability checks, and the master-data
// listings. Register only closes over svc and logger: neither is dereferenced
// while registering, so cmd/openapi can pass a nil service.
//
// Validation is split by concern. Huma owns the wire format: {id} path segments
// and required query parameters are parsed and rejected as 400
// application/problem+json before a handler runs. Domain errors from svc go
// through fail, which logs them and keeps the legacy {"error": "..."}
// application/json body with their existing status codes.
func Register(api huma.API, svc *service.Booking, logger zerolog.Logger) {
	huma.Register(api, huma.Operation{
		OperationID: "health",
		Method:      http.MethodGet,
		Path:        "/health",
		Summary:     "Liveness probe",
		Description: "Reports that the scheduler service is running.",
		Tags:        []string{"health"},
	}, func(ctx context.Context, in *struct{}) (*healthOutput, error) {
		return &healthOutput{Body: healthBody{Status: "ok"}}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "create-appointment",
		Method:        http.MethodPost,
		Path:          "/appointments",
		Summary:       "Create an appointment",
		Tags:          []string{"appointments"},
		DefaultStatus: http.StatusCreated,
	}, func(ctx context.Context, in *createAppointmentInput) (*createAppointmentOutput, error) {
		resp, err := svc.CreateAppointment(ctx, in.Body)
		if err != nil {
			return nil, fail(ctx, logger, "create-appointment", err)
		}
		return &createAppointmentOutput{Body: *resp}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "get-appointment",
		Method:        http.MethodGet,
		Path:          "/appointments/{id}",
		Summary:       "Get an appointment",
		Description:   "Returns one appointment with its allocated resources.",
		Tags:          []string{"appointments"},
		DefaultStatus: http.StatusOK,
	}, func(ctx context.Context, in *appointmentIDInput) (*appointmentOutput, error) {
		resp, err := svc.GetAppointment(ctx, in.ID)
		if err != nil {
			return nil, fail(ctx, logger, "get-appointment", err)
		}
		return &appointmentOutput{Body: *resp}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "list-appointments",
		Method:        http.MethodGet,
		Path:          "/appointments",
		Summary:       "List appointments",
		Description:   "Returns every appointment matching the optional filters. An empty result is serialised as [].",
		Tags:          []string{"appointments"},
		DefaultStatus: http.StatusOK,
	}, func(ctx context.Context, in *listAppointmentsInput) (*appointmentListOutput, error) {
		filter, err := newAppointmentFilter(in)
		if err != nil {
			return nil, fail(ctx, logger, "list-appointments", err)
		}
		appointments, err := svc.ListAppointments(ctx, filter)
		if err != nil {
			return nil, fail(ctx, logger, "list-appointments", err)
		}
		return &appointmentListOutput{Body: appointments}, nil
	})

	// cancelAppointment backs both cancel verbs: PATCH and POST exist for client
	// compatibility, so the two operations share one handler body and differ only
	// in their method and unique operation ID.
	cancelAppointment := func(operation string) func(context.Context, *appointmentIDInput) (*cancelAppointmentOutput, error) {
		return func(ctx context.Context, in *appointmentIDInput) (*cancelAppointmentOutput, error) {
			if err := svc.CancelAppointment(ctx, in.ID); err != nil {
				return nil, fail(ctx, logger, operation, err)
			}
			return &cancelAppointmentOutput{}, nil
		}
	}

	huma.Register(api, huma.Operation{
		OperationID:   "cancel-appointment",
		Method:        http.MethodPatch,
		Path:          "/appointments/{id}/cancel",
		Summary:       "Cancel an appointment",
		Description:   "Cancels the appointment and releases its resources. Cancelling an already-cancelled appointment succeeds.",
		Tags:          []string{"appointments"},
		DefaultStatus: http.StatusNoContent,
	}, cancelAppointment("cancel-appointment"))

	huma.Register(api, huma.Operation{
		OperationID:   "cancel-appointment-post",
		Method:        http.MethodPost,
		Path:          "/appointments/{id}/cancel",
		Summary:       "Cancel an appointment",
		Description:   "POST alias for the PATCH cancel route, for clients that cannot send a bodyless PATCH.",
		Tags:          []string{"appointments"},
		DefaultStatus: http.StatusNoContent,
	}, cancelAppointment("cancel-appointment-post"))

	huma.Register(api, huma.Operation{
		OperationID:   "check-availability",
		Method:        http.MethodGet,
		Path:          "/availability",
		Summary:       "Check slot availability",
		Description:   "Reports whether technicians and service bays are free for the requested slot.",
		Tags:          []string{"availability"},
		DefaultStatus: http.StatusOK,
	}, func(ctx context.Context, in *availabilityInput) (*availabilityOutput, error) {
		resp, err := svc.CheckAvailability(ctx, service.CheckAvailabilityRequest{
			DealershipID:  in.DealershipID,
			ServiceTypeID: in.ServiceTypeID,
			StartTime:     in.StartTime,
		})
		if err != nil {
			return nil, fail(ctx, logger, "check-availability", err)
		}
		return &availabilityOutput{Body: *resp}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "list-dealerships",
		Method:        http.MethodGet,
		Path:          "/dealerships",
		Summary:       "List dealerships",
		Description:   "Returns every dealership with its operating timezone.",
		Tags:          []string{"master-data"},
		DefaultStatus: http.StatusOK,
	}, func(ctx context.Context, in *struct{}) (*dealershipListOutput, error) {
		dealerships, err := svc.ListDealerships(ctx)
		if err != nil {
			return nil, fail(ctx, logger, "list-dealerships", err)
		}
		return &dealershipListOutput{Body: dealerships}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID:   "list-service-types",
		Method:        http.MethodGet,
		Path:          "/service-types",
		Summary:       "List service types",
		Description:   "Returns every service type with its fixed duration.",
		Tags:          []string{"master-data"},
		DefaultStatus: http.StatusOK,
	}, func(ctx context.Context, in *struct{}) (*serviceTypeListOutput, error) {
		serviceTypes, err := svc.ListServiceTypes(ctx)
		if err != nil {
			return nil, fail(ctx, logger, "list-service-types", err)
		}
		return &serviceTypeListOutput{Body: serviceTypes}, nil
	})
}
