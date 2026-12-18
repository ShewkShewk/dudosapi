package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// The span name and http.route label must be the ServeMux pattern, not the raw
// path: raw paths carry tournament ids and would explode metric cardinality.
func TestInstrumentHandlerUsesRoutePattern(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /tournaments/{id}/events", func(w http.ResponseWriter, r *http.Request) {})
	h := instrumentHandler(mux, otelhttp.WithTracerProvider(tp), otelhttp.WithMeterProvider(mp))

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/tournaments/36435/events", nil))

	ended := spans.Ended()
	if len(ended) != 1 {
		t.Fatalf("got %d spans, want 1", len(ended))
	}
	if got, want := ended[0].Name(), "GET /tournaments/{id}/events"; got != want {
		t.Errorf("span name = %q, want %q", got, want)
	}

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("collect metrics: %v", err)
	}
	route, found := "", false
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name != "http.server.request.duration" {
				continue
			}
			found = true
			hist := m.Data.(metricdata.Histogram[float64])
			for _, dp := range hist.DataPoints {
				if v, ok := dp.Attributes.Value(attribute.Key("http.route")); ok {
					route = v.AsString()
				}
			}
		}
	}
	if !found {
		t.Fatal("no http.server.request.duration metric recorded")
	}
	if want := "/tournaments/{id}/events"; route != want {
		t.Errorf("http.route = %q, want %q", route, want)
	}
}

func TestSqlcSpanName(t *testing.T) {
	ctx := context.Background()
	for stmt, want := range map[string]string{
		"-- name: GetLoadedTournaments :many\nSELECT id FROM tournaments": "GetLoadedTournaments",
		"-- name: InsertBallots :batchexec\nINSERT INTO ballots(id)":      "InsertBallots",
		"SELECT 1": "SELECT",
	} {
		if got := sqlcSpanName(ctx, stmt); got != want {
			t.Errorf("sqlcSpanName(%q) = %q, want %q", stmt, got, want)
		}
	}
}

func TestTelemetryDisabledWithoutEndpoint(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	shutdown, err := setupTelemetry(context.Background())
	if err != nil {
		t.Fatalf("setupTelemetry: %v", err)
	}
	if err := shutdown(context.Background()); err != nil {
		t.Errorf("shutdown: %v", err)
	}
}
