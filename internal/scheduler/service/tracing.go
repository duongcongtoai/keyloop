package service

import (
	"fmt"

	"github.com/duongcongtoai/keyloop/internal/scheduler/model"
	"github.com/duongcongtoai/keyloop/tracing"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// tracer records the spans of the booking service: one span per method on the
// booking critical path, named with the receiver-qualified Go function name, the
// same string the per-function logger puts in its `func` field, so a span and its
// log lines are found by the same word.
//
// Only CheckAvailability, CreateAppointment, and CancelAppointment are spanned.
// They are the methods that make a booking decision or change one, so their
// duration is the number worth reading. The read-only methods are not spanned:
// a single indexed lookup or a short list has no variable latency to reveal, and
// a span for it would only push the interesting ones down the list. They still
// build their logger with tracing.WithTrace, so their log lines carry the
// enclosing booking trace_id and the trace remains the index and the log the
// detail.
var tracer = tracing.Tracer("keyloop/scheduler/service")

// The keyloop.outcome attribute values of Booking.CreateAppointment: how the
// bounded candidate-pair retry ended.
const (
	// outcomeSuccess means a candidate pair was written.
	outcomeSuccess = "success"

	// outcomeConflict means every candidate pair conflicted.
	outcomeConflict = "conflict"
)

// recordFault marks span as failed when err is not a classified domain outcome.
//
// A nil error does nothing. model.IsDomainError is the single predicate both
// fault rules use, this one and the store span rule in
// internal/scheduler/model, so a business outcome such as a conflict or a
// validation reject is clean on both sides and cannot be failed on one of them.
//
// The error text is kept out of the trace on purpose. The errors that reach this
// function are unclassified ones, in practice raw GORM and pgx driver errors, and
// db/gorm documents that the pgx driver echoes the connection string, password
// included, in a parse error: exporting the message here would be a second exit
// for that text, straight to whatever backend OTEL_EXPORTER_OTLP_ENDPOINT names,
// with no redaction. So the span records only the error type, in error.type, and
// a fixed status description. The caller's log line already carries the full
// error and the same trace_id, and log lines are subject to the DSN rules of
// docs/patterns.md §2. That is the design: the trace is the index, the log is
// the detail.
func recordFault(span trace.Span, err error) {
	if err == nil || model.IsDomainError(err) {
		return
	}

	span.SetAttributes(attribute.String("error.type", fmt.Sprintf("%T", err)))
	span.SetStatus(codes.Error, "internal error")
}
