// Package telemetry exports traces over OTLP/HTTP, configured by the standard OTEL_* environment variables.
package telemetry

import (
	"context"
	"net/http"
	"os"
	"strings"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.43.0"
	"go.opentelemetry.io/otel/trace"
)

// Tracer creates the spans of yafe. It is a no-op until Setup enables tracing.
var Tracer = otel.Tracer(name)

const name = "yafe"

// Setup enables tracing if OTEL_EXPORTER_OTLP_ENDPOINT or OTEL_EXPORTER_OTLP_TRACES_ENDPOINT is set.
// The returned function flushes the remaining spans.
func Setup(ctx context.Context, version string) (func(context.Context) error, error) {
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "" && os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT") == "" {
		return func(context.Context) error { return nil }, nil
	}

	exporter, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, err
	}
	// the environment comes last, so OTEL_SERVICE_NAME overrides the default name
	res, err := resource.New(ctx,
		resource.WithAttributes(semconv.ServiceName(name), semconv.ServiceVersion(version)),
		resource.WithTelemetrySDK(),
		resource.WithFromEnv(),
	)
	if err != nil {
		return nil, err
	}

	provider := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter), sdktrace.WithResource(res))
	otel.SetTracerProvider(provider)
	// Only while enabled, so that without tracing no trace context of a client is taken over
	otel.SetTextMapPropagator(propagation.TraceContext{})
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		log.Warn().Err(err).Msg("Tracing failed")
	}))
	log.Info().Msg("Tracing enabled, exporting spans over OTLP/HTTP")
	// OTEL_BSP_EXPORT_TIMEOUT limits each export, the last ones on shutdown too
	return provider.Shutdown, nil
}

// Fail marks span failed with err, as its status and as an exception event, which carries the message.
func Fail(span trace.Span, err error) {
	span.RecordError(err)
	span.SetStatus(codes.Error, err.Error())
}

// End ends span, marking it failed with err unless it is nil.
func End(span trace.Span, err error) {
	if err != nil {
		Fail(span, err)
	}
	span.End()
}

// StartOperation starts a span for an operation such as a file access, but only within a trace: as a trace of its own,
// it would be noise, e.g. the queue polling for jobs. The attributes name what it operates on.
func StartOperation(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	if !trace.SpanContextFromContext(ctx).IsValid() {
		return ctx, trace.SpanFromContext(ctx)
	}
	return Tracer.Start(ctx, name, trace.WithAttributes(attrs...))
}

// EndOperation ends the span of an operation, recording *err on it. Unlike End, it doesn't mark the span failed,
// because callers expect some errors, such as a flow which doesn't exist.
func EndOperation(span trace.Span, err *error) {
	if *err != nil {
		span.RecordError(*err)
	}
	span.End()
}

// WithTraceParent returns ctx with the remote span of traceparent as parent.
func WithTraceParent(ctx context.Context, traceparent string) context.Context {
	return otel.GetTextMapPropagator().Extract(ctx, propagation.MapCarrier{"traceparent": traceparent})
}

// TraceParent returns the W3C traceparent of the span in ctx, or "" without one.
func TraceParent(ctx context.Context) string {
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	return carrier.Get("traceparent")
}

// Middleware traces requests to the API, continuing the trace of a traceparent header. The response's traceresponse
// header names the trace, so errors shown to users can be looked up.
// Wrap the API's mux in otelhttp.RouteMiddleware to name spans after the matched route.
func Middleware(next http.Handler) http.Handler {
	return otelhttp.NewHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if traceparent := TraceParent(r.Context()); traceparent != "" {
			w.Header().Set("traceresponse", traceparent)
		}
		next.ServeHTTP(w, r)
	}), name, otelhttp.WithServerName(name), otelhttp.WithRouteTracking(), otelhttp.WithFilter(func(r *http.Request) bool {
		_, route, ok := strings.Cut(r.URL.Path, "/api/v1")
		return ok && !untracedRoutes[route]
	}))
}

// untracedRoutes are asked for on every page load of the web interface, traces of them would bury the requests that
// do work
var untracedRoutes = map[string]bool{"/profile": true, "/auth/config": true}

// LogHook adds the trace ID to log events given a traced context with Ctx.
type LogHook struct{}

func (LogHook) Run(e *zerolog.Event, _ zerolog.Level, _ string) {
	if sc := trace.SpanContextFromContext(e.GetCtx()); sc.HasTraceID() {
		e.Str("trace_id", sc.TraceID().String())
	}
}
