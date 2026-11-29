// Package tracing installs the OpenTelemetry tracer provider, the W3C text-map
// propagator, and the trace_id and span_id fields the logger correlates spans
// with. It is a reusable helper package in the shape of log and metrics: it
// knows how to build and export spans, and nothing about the domain.
package tracing

import (
	"context"
	"fmt"
	"math"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// The environment variables Setup reads, and nothing else. The three names are
// the standard OpenTelemetry ones for these settings, so an operator sets them
// the same way as for any other OTLP client. Other OTEL_* variables are not
// honoured: OTEL_TRACES_SAMPLER is ignored because the sampler is always
// parent-based with a trace-ID ratio root decision (see sampler), and
// OTEL_RESOURCE_ATTRIBUTES is not merged into the resource.
const (
	// envEndpoint is the OTLP/HTTP receiver of the spans. Unset means no
	// tracing and no dial.
	envEndpoint = "OTEL_EXPORTER_OTLP_ENDPOINT"

	// envServiceName overrides the service.name resource attribute.
	envServiceName = "OTEL_SERVICE_NAME"

	// envSamplerArg carries the root trace-ID sampling ratio.
	envSamplerArg = "OTEL_TRACES_SAMPLER_ARG"
)

const (
	// defaultServiceName identifies this application when the environment
	// does not.
	defaultServiceName = "keyloop"

	// defaultSampleRatio records every trace, which is what a local
	// walkthrough needs: a span that silently disappears cannot be debugged.
	defaultSampleRatio = 1.0
)

// setupDone records that Setup has run. The global tracer provider binds a
// tracer to the provider installed at the moment the tracer was handed out, and
// only the first replacement reaches the tracers created before it, so Setup
// installs global state once per process and later calls change nothing.
var setupDone atomic.Bool

// Setup installs the global tracer provider and text-map propagator.
//
// With OTEL_EXPORTER_OTLP_ENDPOINT unset it builds no exporter at all, so the
// process never dials a collector, and it leaves the global provider alone: the
// default one records nothing, which is the behaviour a run without a backend
// wants. With it set the spans leave through an OTLP/HTTP batch processor; the
// exporter reads the endpoint and its headers from the standard environment
// variables itself. The propagator is the W3C trace context in both cases.
//
// Only the first call installs anything. A second call logs a warning and
// returns a no-op shutdown, because rebinding the provider then would leave the
// tracers already handed out pointing at the first one, silently splitting the
// pipeline.
//
// The returned shutdown function is never nil, even on an error, so a caller
// that continues can still call it. The caller owns the timeout: Setup imposes
// none.
func Setup(ctx context.Context, logger zerolog.Logger) (shutdown func(context.Context) error, err error) {
	log := logger.With().Str("func", "Setup").Logger()

	// The SDK and the exporter report their own failures through this handler.
	// Left at the default they write plain-text lines to stderr, which corrupts
	// the JSON log stream this repository standardises on (docs/patterns.md §2).
	// Only the first SetErrorHandler takes effect for handlers handed out before
	// it, so one call here covers both paths below.
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		log.Debug().Err(err).Msg("opentelemetry reported an error")
	}))

	if !setupDone.CompareAndSwap(false, true) {
		log.Warn().Msg("tracing is already set up, leaving the installed provider alone")
		return noopShutdown, nil
	}

	otel.SetTextMapPropagator(propagation.TraceContext{})

	endpoint := strings.TrimSpace(os.Getenv(envEndpoint))
	if endpoint == "" {
		// No global provider is installed here on purpose. The default one is
		// already non-recording, and replacing it would consume the single
		// binding the SDK allows, so a later Setup with a real endpoint could
		// never reach the tracers service and model capture at init.
		log.Info().Msg("tracing disabled: OTEL_EXPORTER_OTLP_ENDPOINT is unset")
		return noopShutdown, nil
	}

	exporter, err := otlptracehttp.New(ctx)
	if err != nil {
		log.Error().Err(err).Msg("create otlp trace exporter failed")
		return noopShutdown, fmt.Errorf("create otlp trace exporter: %w", err)
	}

	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSpanProcessor(sdktrace.NewBatchSpanProcessor(exporter)),
		sdktrace.WithResource(serviceResource(log)),
		sdktrace.WithSampler(sampler(log)),
	)
	otel.SetTracerProvider(tp)

	log.Info().Str("endpoint", endpoint).Msg("tracing enabled")
	return tp.Shutdown, nil
}

// Tracer returns the named tracer used by instrumentation in this application.
//
// It reads the global provider, and that binding is one-way: the SDK swaps the
// tracers handed out before the first provider install over to that first
// provider, and a later install never reaches them again. Spans started before
// the install stay non-recording too. That is why Setup installs at most once,
// and why cmd/server calls it before building anything that takes a tracer.
func Tracer(name string) trace.Tracer {
	return otel.Tracer(name)
}

// WithTrace returns logger with the current span's trace_id and span_id attached.
//
// A nil context, or one that carries no valid span context, returns the logger
// unchanged. That is what lets the same code path run with tracing disabled,
// when no endpoint is set and the global provider records nothing, and under a
// test that never started a span.
func WithTrace(ctx context.Context, logger zerolog.Logger) zerolog.Logger {
	if ctx == nil {
		return logger
	}

	sc := trace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return logger
	}

	return logger.With().
		Str("trace_id", sc.TraceID().String()).
		Str("span_id", sc.SpanID().String()).
		Logger()
}

// noopShutdown is the shutdown function of a provider that was never built.
func noopShutdown(context.Context) error { return nil }

// sampler builds the parent-based sampler: the root decision is the trace-ID
// ratio and every child inherits it, so a sampled trace is never half recorded.
func sampler(log zerolog.Logger) sdktrace.Sampler {
	return sdktrace.ParentBased(sdktrace.TraceIDRatioBased(sampleRatio(log)))
}

// sampleRatio reads OTEL_TRACES_SAMPLER_ARG, clamps it to [0, 1], and falls
// back to the default on a value that is empty or unparseable rather than
// failing startup over a typo in the environment.
func sampleRatio(log zerolog.Logger) float64 {
	raw := strings.TrimSpace(os.Getenv(envSamplerArg))
	if raw == "" {
		return defaultSampleRatio
	}

	ratio, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(ratio) {
		log.Debug().Str("value", raw).Msg("invalid OTEL_TRACES_SAMPLER_ARG, using the default ratio")
		return defaultSampleRatio
	}

	return min(max(ratio, 0), 1)
}

// serviceResource describes the process the spans come from. The keys are the
// standard semantic-convention ones, so a backend groups spans by service
// without knowing this repository.
func serviceResource(log zerolog.Logger) *resource.Resource {
	attrs := []attribute.KeyValue{attribute.String("service.name", serviceName())}
	if version := serviceVersion(); version != "" {
		attrs = append(attrs, attribute.String("service.version", version))
	}

	// The SDK default carries telemetry.sdk and host attributes; merging puts
	// the service attributes over them. Merging a schemaless resource cannot
	// conflict, so the error is unreachable, but the fallback keeps the
	// service identity either way.
	merged, err := resource.Merge(resource.Default(), resource.NewSchemaless(attrs...))
	if err != nil {
		log.Debug().Err(err).Msg("merge default trace resource failed, using the service attributes")
		return resource.NewSchemaless(attrs...)
	}
	return merged
}

// serviceName is OTEL_SERVICE_NAME, or this application's name when unset.
func serviceName() string {
	if name := strings.TrimSpace(os.Getenv(envServiceName)); name != "" {
		return name
	}
	return defaultServiceName
}

// serviceVersion is the main module version the binary was built from. A build
// without module information reports nothing, so the attribute is left out
// rather than carrying a placeholder.
func serviceVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}

	version := strings.TrimSpace(info.Main.Version)
	if version == "" || version == "(devel)" {
		return ""
	}
	return version
}
