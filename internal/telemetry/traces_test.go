package telemetry

import (
	"context"
	"github.com/go-chi/chi/v5"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	collector "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestTracePropagationAndExport(t *testing.T) {
	payload := make(chan []byte, 1)
	collectorServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		payload <- b
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(200)
	}))
	defer collectorServer.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", collectorServer.URL+"/v1/traces")
	recorder, err := New(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	router.Use(func(next http.Handler) http.Handler { return recorder.Handler("business", next) })
	router.Get("/voices/{id}", func(w http.ResponseWriter, r *http.Request) {
		sc := trace.SpanContextFromContext(r.Context())
		if sc.TraceID().String() != "abababababababababababababababab" {
			t.Error("lost trace ID")
		}
		header := http.Header{}
		traceContext.Inject(r.Context(), propagation.HeaderCarrier(header))
		if header.Get("traceparent") == "" {
			t.Error("missing outbound context")
		}
		w.Header().Set("X-Request-Id", "req_test")
	})
	req := httptest.NewRequest("GET", "/voices/sensitive-voice?key=test-secret", nil)
	req.Header.Set("traceparent", "00-abababababababababababababababab-0101010101010101-01")
	router.ServeHTTP(httptest.NewRecorder(), req)
	ctx, stop := context.WithTimeout(context.Background(), 4*time.Second)
	defer stop()
	if err = recorder.Close(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case b := <-payload:
		var data collector.ExportTraceServiceRequest
		if err := proto.Unmarshal(b, &data); err != nil {
			t.Fatal(err)
		}
		span := data.ResourceSpans[0].ScopeSpans[0].Spans[0]
		if span.Name != "GET /voices/{id}" || strings.Contains(data.String(), "sensitive-voice") || strings.Contains(data.String(), "test-secret") {
			t.Fatal("unexpected span attributes", span.Name)
		}
	case <-ctx.Done():
		t.Fatal("no exported trace")
	}
}

func TestTraceExportPolicy(t *testing.T) {
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set("traceparent", "00-abababababababababababababababab-0101010101010101-01")
	req.Header.Set("tracestate", "tenant=private")
	ctx := traceContext.Extract(context.Background(), propagation.HeaderCarrier(req.Header))
	t.Setenv("DOLPHIN_TRACE_UPSTREAM_HOSTS", "speech.internal")
	for host, want := range map[string]bool{"speech.internal": true, "vendor.example": false} {
		h := http.Header{}
		InjectUpstream(ctx, &url.URL{Host: host}, h)
		if (h.Get("traceparent") != "") != want || h.Get("tracestate") != "" {
			t.Fatal(host, h)
		}
	}
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "http://localhost:1")
	for _, tc := range []struct{ name, value string }{{"OTEL_SDK_DISABLED", "true"}, {"OTEL_TRACES_EXPORTER", "none"}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.name, tc.value)
			tr, err := New(ctx)
			if err != nil || tr.provider != nil {
				t.Fatal("exporter should be disabled", err)
			}
		})
	}
}
