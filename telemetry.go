package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/exaring/otelpgx"
	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/contrib/detectors/gcp"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/contrib/instrumentation/runtime"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
)

// version is the build's commit SHA, set with -ldflags "-X main.version=...".
var version = "dev"

const serviceName = "dudosapi"

// telemetryEnabled reports whether telemetry should be exported. It is off
// unless an OTLP endpoint is configured, so local runs and the test suite (which
// has no secrets and no collector) export nothing and need no configuration.
// OTEL_SDK_DISABLED=true turns it off even when an endpoint is set.
func telemetryEnabled() bool {
	if strings.EqualFold(os.Getenv("OTEL_SDK_DISABLED"), "true") {
		return false
	}
	return os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != ""
}

// setupTelemetry installs global OpenTelemetry tracer and meter providers that
// export over OTLP/HTTP. All exporter settings — endpoint, auth headers,
// sampler, metric export interval — come from the standard OTEL_* environment
// variables, which the exporters and SDK read themselves.
//
// When telemetry is disabled it installs nothing, leaving the global no-op
// providers in place, and returns a shutdown func that does nothing.
//
// The returned shutdown func flushes buffered spans and metrics; call it before
// the process exits or the last batch is lost.
func setupTelemetry(ctx context.Context) (shutdown func(context.Context) error, err error) {
	noop := func(context.Context) error { return nil }
	if !telemetryEnabled() {
		log.Printf("telemetry disabled: OTEL_EXPORTER_OTLP_ENDPOINT is not set")
		return noop, nil
	}

	res, err := resource.New(ctx,
		resource.WithTelemetrySDK(),
		// Cloud Run service, revision, region and instance id.
		resource.WithDetectors(gcp.NewDetector()),
		resource.WithAttributes(
			semconv.ServiceName(serviceName),
			semconv.ServiceVersion(version),
		),
		// Last, so OTEL_SERVICE_NAME / OTEL_RESOURCE_ATTRIBUTES win.
		resource.WithFromEnv(),
	)
	if errors.Is(err, resource.ErrPartialResource) || errors.Is(err, resource.ErrSchemaURLConflict) {
		// Some detector could not run (e.g. not on GCP); keep what we have.
		log.Printf("telemetry: partial resource: %v", err)
	} else if err != nil {
		return noop, fmt.Errorf("telemetry resource: %w", err)
	}

	traceExporter, err := otlptracehttp.New(ctx)
	if err != nil {
		return noop, fmt.Errorf("otlp trace exporter: %w", err)
	}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(traceExporter),
		sdktrace.WithResource(res),
	)

	metricExporter, err := otlpmetrichttp.New(ctx)
	if err != nil {
		_ = tp.Shutdown(ctx)
		return noop, fmt.Errorf("otlp metric exporter: %w", err)
	}
	mp := sdkmetric.NewMeterProvider(
		sdkmetric.WithReader(sdkmetric.NewPeriodicReader(metricExporter)),
		sdkmetric.WithResource(res),
	)

	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(mp)
	// No global propagator is set, on purpose: incoming traceparent headers are
	// ignored and every request starts a root span. Cloud Run's front end
	// injects its own traceparent, sampled at Cloud Trace's rate, and the
	// default parent-based sampler would drop most of our traces because of it.
	// We call nothing instrumented downstream, so there is nothing to propagate.

	if err := runtime.Start(); err != nil {
		log.Printf("telemetry: unable to start runtime metrics: %v", err)
	}

	log.Printf("telemetry enabled: service.version=%s", version)
	return func(ctx context.Context) error {
		return errors.Join(tp.Shutdown(ctx), mp.Shutdown(ctx))
	}, nil
}

// instrumentHandler wraps the router so every request gets a server span and
// HTTP server metrics. The route pattern ("POST /tournaments/{id}/import"),
// not the raw path, names the span and labels the metrics, which keeps
// cardinality bounded. RouteMiddleware must sit directly around the mux.
func instrumentHandler(mux http.Handler, opts ...otelhttp.Option) http.Handler {
	opts = append([]otelhttp.Option{otelhttp.WithRouteTracking()}, opts...)
	return otelhttp.NewHandler(otelhttp.RouteMiddleware(mux), serviceName, opts...)
}

// newPgxTracer traces Postgres queries, naming each span after its sqlc query
// (e.g. "GetLoadedTournaments") and recording the statement text but never its
// parameters, which can hold student and judge data.
func newPgxTracer(opts ...otelpgx.Option) pgxTracer {
	opts = append([]otelpgx.Option{
		otelpgx.WithSpanNameCtxFunc(sqlcSpanName),
		// One span per pool acquire doubles the span count for little insight.
		otelpgx.WithDisableAcquireTracer(),
	}, opts...)
	return pgxTracer{otelpgx.NewTracer(opts...)}
}

// pgxTracer is otelpgx's tracer without per-statement batch spans. An import
// inserts every ballot, entry and section through pgx batches, so otelpgx's
// default of one span per queued statement would produce thousands of spans per
// import. The batch as a whole is still traced by TraceBatchStart/End.
type pgxTracer struct {
	*otelpgx.Tracer
}

func (pgxTracer) TraceBatchQuery(context.Context, *pgx.Conn, pgx.TraceBatchQueryData) {}

// sqlcSpanName returns the query name from sqlc's "-- name: <Name> :<kind>"
// header, falling back to otelpgx's default (the SQL operation, e.g. SELECT).
func sqlcSpanName(ctx context.Context, stmt string) string {
	if rest, ok := strings.CutPrefix(stmt, "-- name: "); ok {
		if name, _, _ := strings.Cut(rest, " "); name != "" {
			return name
		}
	}
	return otelpgx.SQLOperationName(ctx, stmt)
}
