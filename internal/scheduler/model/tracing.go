package model

import (
	"errors"
	"fmt"

	"github.com/duongcongtoai/keyloop/tracing"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// tracer records the spans of the GORM store: one span per store call on the
// booking critical path, named with the receiver-qualified Go function name, the
// same string the per-function logger puts in its `func` field. The store spans
// are children of the service span that issued the call because that span is
// carried by ctx.
//
// Only FindEligibleTechnicians, FindEligibleServiceBays, CreateAppointment, and
// CancelAppointment are spanned: they are the queries whose cost varies and the
// writes where concurrent bookings contend. The single-row reads and the list
// queries are not spanned, and that is a deletion rather than a runtime filter, so
// a reader who finds a tracer.Start here sees a call worth timing. Those methods
// still build their logger with tracing.WithTrace, so their log lines carry the
// trace_id of the booking that issued them.
var tracer = tracing.Tracer("keyloop/scheduler/model")

// domainSentinels is the single source of truth for what this repository calls a
// domain outcome: a classified result the caller acts on rather than a fault.
// IsDomainError is the only reader of the list, and it is the predicate both
// trace fault rules use, the store span rule in this package and the service
// span rule in internal/scheduler/service, so a sentinel declared here is a
// business outcome on both spans at once and the two cannot drift apart. The
// metrics reason labels in internal/scheduler/service/metrics.go map this same
// set onto label values: a new sentinel needs its label there too, and forgetting
// that mislabels a counter rather than splitting a trace.
var domainSentinels = []error{
	ErrNotFound,
	ErrConflict,
	ErrInvalidInput,
	ErrVehicleCustomerMismatch,
	ErrOutsideOperatingHours,
	ErrNoEligibleTechnician,
	ErrNoEligibleBay,
	ErrOperatingHoursViolation,
}

// IsDomainError reports whether err is one of the classified outcomes in this
// package, which callers treat as a business outcome rather than a fault.
//
// A nil error is not a domain error: there is no outcome to report. Matching
// runs on errors.Is, so a wrapped sentinel is classified like the sentinel
// itself.
func IsDomainError(err error) bool {
	if err == nil {
		return false
	}

	for _, sentinel := range domainSentinels {
		if errors.Is(err, sentinel) {
			return true
		}
	}

	return false
}

// recordFault marks span as failed when err is not a classified domain outcome.
//
// A nil error does nothing; a sentinel from errors.go is an expected outcome and
// is not recorded either. Anything else is an unclassified failure, and the span
// records only its type, in error.type, plus a fixed status description.
//
// The error text is kept out of the trace on purpose. The errors that reach this
// function are, in practice, raw GORM and pgx driver errors, and db/gorm
// documents that the pgx driver echoes the connection string, password included,
// in a parse error: exporting the message here would be a second exit for that
// text, straight to whatever backend OTEL_EXPORTER_OTLP_ENDPOINT names, with no
// redaction. The caller's log line already carries the full error and the same
// trace_id, and log lines are subject to the DSN rules of docs/patterns.md §2.
// That is the design: the trace is the index, the log is the detail.
func recordFault(span trace.Span, err error) {
	if err == nil || IsDomainError(err) {
		return
	}

	span.SetAttributes(attribute.String("error.type", fmt.Sprintf("%T", err)))
	span.SetStatus(codes.Error, "internal error")
}
