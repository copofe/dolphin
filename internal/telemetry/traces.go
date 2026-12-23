package telemetry

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// traceContext carries W3C IDs only. Headers, query strings, text, audio and
// arbitrary baggage must never become telemetry attributes.
var traceContext propagation.TraceContext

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
	serviceName := strings.TrimSpace(os.Getenv("OTEL_SERVICE_NAME"))
	if serviceName == "" {
		serviceName = "dolphin"
	}
	t.provider = sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", serviceName))),
	)
	return t, nil
}

func (t *Traces) Close(ctx context.Context) error {
	if t == nil || t.provider == nil {
		return nil
	}
	return t.provider.Shutdown(ctx)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Flush() {
	_ = http.NewResponseController(s.ResponseWriter).Flush()
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (t *Traces) Handler(plane string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := traceContext.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
		if t == nil || t.provider == nil {
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		ctx, span := t.provider.Tracer("dolphin").Start(ctx, plane, trace.WithSpanKind(trace.SpanKindServer))
		defer span.End()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r.WithContext(ctx))
		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		if route := chi.RouteContext(ctx); route != nil && route.RoutePattern() != "" {
			pattern := route.RoutePattern()
			span.SetName(r.Method + " " + pattern)
			span.SetAttributes(attribute.String("http.route", pattern))
		}
		span.SetAttributes(
			attribute.Int("http.response.status_code", status),
			attribute.String("gateway.plane", plane),
			attribute.String("gateway.request_id", w.Header().Get("X-Request-Id")),
		)
		if status >= 500 {
			span.SetStatus(codes.Error, http.StatusText(status))
		}
	})
}

var (
	upstreamHostsMu  sync.RWMutex
	upstreamHostsRaw string
	upstreamHostsSet []string
)

func allowedUpstreamHosts() []string {
	raw := os.Getenv("DOLPHIN_TRACE_UPSTREAM_HOSTS")
	upstreamHostsMu.RLock()
	if raw == upstreamHostsRaw {
		hosts := upstreamHostsSet
		upstreamHostsMu.RUnlock()
		return hosts
	}
	upstreamHostsMu.RUnlock()

	var parsed []string
	for host := range strings.SplitSeq(raw, ",") {
		if h := strings.TrimSpace(host); h != "" {
			parsed = append(parsed, h)
		}
	}
	upstreamHostsMu.Lock()
	upstreamHostsRaw = raw
	upstreamHostsSet = parsed
	upstreamHostsMu.Unlock()
	return parsed
}

// InjectUpstream propagates W3C traceparent only to endpoints explicitly named
// in DOLPHIN_TRACE_UPSTREAM_HOSTS (comma-separated hostnames).
func InjectUpstream(ctx context.Context, endpoint *url.URL, h http.Header) {
	if endpoint == nil || h == nil {
		return
	}
	targetHost := endpoint.Hostname()
	if targetHost == "" {
		return
	}
	for _, host := range allowedUpstreamHosts() {
		if strings.EqualFold(host, targetHost) {
			sc := trace.SpanContextFromContext(ctx).WithTraceState(trace.TraceState{})
			traceContext.Inject(trace.ContextWithSpanContext(ctx, sc), propagation.HeaderCarrier(h))
			return
		}
	}
}
