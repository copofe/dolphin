package telemetry

import (
	"context"
	"errors"
	"github.com/go-chi/chi/v5"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// TraceContext carries W3C IDs only. Headers, query strings, text, audio and
// arbitrary baggage must never become telemetry attributes.
var TraceContext propagation.TraceContext

type Traces struct{ provider *sdktrace.TracerProvider }

func New(ctx context.Context) (*Traces, error) {
	t := &Traces{}
	endpoint := os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT")
	if endpoint == "" {
		endpoint = os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	}
	if strings.EqualFold(os.Getenv("OTEL_SDK_DISABLED"), "true") || os.Getenv("OTEL_TRACES_EXPORTER") == "none" || endpoint == "" {
		return t, nil
	}
	proto := os.Getenv("OTEL_EXPORTER_OTLP_TRACES_PROTOCOL")
	if proto == "" {
		proto = os.Getenv("OTEL_EXPORTER_OTLP_PROTOCOL")
	}
	if proto == "" {
		proto = "http/protobuf"
		if u, err := url.Parse(endpoint); err == nil && u.Port() == "4317" {
			proto = "grpc"
		}
	}
	var exporter sdktrace.SpanExporter
	var err error
	switch proto {
	case "http/protobuf":
		exporter, err = otlptracehttp.New(ctx)
	case "grpc":
		exporter, err = otlptracegrpc.New(ctx)
	default:
		return nil, errors.New("unsupported OTLP trace protocol")
	}

	if err != nil {
		return nil, err
	}
	t.provider = sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter), sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", "voice-gateway"))))
	return t, nil
}
func (t *Traces) Close(ctx context.Context) error {
	if t == nil || t.provider == nil {
		return nil
	}
	return t.provider.Shutdown(ctx)
}
func (t *Traces) Handler(plane string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := TraceContext.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
		if t.provider == nil {
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		ctx, span := t.provider.Tracer("voice-gateway").Start(ctx, plane, trace.WithSpanKind(trace.SpanKindServer))
		defer span.End()
		next.ServeHTTP(w, r.WithContext(ctx))
		if route := chi.RouteContext(ctx); route != nil && route.RoutePattern() != "" {
			pattern := route.RoutePattern()
			span.SetName(r.Method + " " + pattern)
			span.SetAttributes(attribute.String("http.route", pattern))
		}
		span.SetAttributes(attribute.String("gateway.plane", plane), attribute.String("gateway.request_id", w.Header().Get("X-Request-Id")))
	})
}

// Remote vendors are independent trust domains. Propagate only traceparent
// to the endpoints explicitly named by the operator.
func InjectUpstream(ctx context.Context, endpoint *url.URL, h http.Header) {
	for host := range strings.SplitSeq(os.Getenv("VG_TRACE_UPSTREAM_HOSTS"), ",") {
		if host = strings.TrimSpace(host); host != "" && strings.EqualFold(host, endpoint.Hostname()) {
			sc := trace.SpanContextFromContext(ctx).WithTraceState(trace.TraceState{})
			TraceContext.Inject(trace.ContextWithSpanContext(ctx, sc), propagation.HeaderCarrier(h))
			return
		}
	}
}
