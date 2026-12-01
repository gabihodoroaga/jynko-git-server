package tracing

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	cloudtrace "github.com/GoogleCloudPlatform/opentelemetry-operations-go/exporter/trace"
	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
	"go.opentelemetry.io/otel/trace"
)

const (
	defaultServiceName = "jynko-git-server"
	tracerName         = "github.com/gabihodoroaga/jynko-git-server/internal/tracing"
	apiRootAttrKey     = attribute.Key("jynko.api_call")
)

type apiCallContextKey struct{}

// Config controls OpenTelemetry tracing initialization and GCP Cloud Trace export.
type Config struct {
	Enabled        bool
	ProjectID      string
	ServiceName    string
	ServiceVersion string
}

// Init configures the global OpenTelemetry TracerProvider and text map propagator.
// When cfg.Enabled is false, tracing remains a no-op and a no-op shutdown function is returned.
func Init(ctx context.Context, cfg Config) (func(context.Context) error, error) {
	if !cfg.Enabled {
		return func(context.Context) error { return nil }, nil
	}

	var opts []cloudtrace.Option
	if proj := strings.TrimSpace(cfg.ProjectID); proj != "" {
		opts = append(opts, cloudtrace.WithProjectID(proj))
	}

	exporter, err := cloudtrace.New(opts...)
	if err != nil {
		return nil, fmt.Errorf("create cloud trace exporter: %w", err)
	}

	tp := NewTracerProviderWithExporter(ctx, exporter, cfg.ServiceName, cfg.ServiceVersion)
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	return tp.Shutdown, nil
}

// NewTracerProviderWithExporter builds an SDK TracerProvider with the given exporter,
// enforcing that all sampled/exported spans have an API call parent and excluding
// GCP Cloud Trace and Cloud Monitoring export spans.
func NewTracerProviderWithExporter(ctx context.Context, exporter sdktrace.SpanExporter, serviceName, serviceVersion string) *sdktrace.TracerProvider {
	svcName := strings.TrimSpace(serviceName)
	if svcName == "" {
		svcName = defaultServiceName
	}

	attrs := []attribute.KeyValue{
		semconv.ServiceName(svcName),
	}
	if ver := strings.TrimSpace(serviceVersion); ver != "" {
		attrs = append(attrs, semconv.ServiceVersion(ver))
	}

	res, err := resource.New(ctx,
		resource.WithAttributes(attrs...),
		resource.WithTelemetrySDK(),
	)
	if err != nil {
		res = resource.Default()
	}

	filtered := &filteringExporter{inner: exporter}
	return sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(filtered),
		sdktrace.WithSampler(apiParentSampler{}),
		sdktrace.WithResource(res),
	)
}

// withAPICallContext marks ctx as originating from an API call so the sampler
// allows the root API span and all descendant spans.
func withAPICallContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, apiCallContextKey{}, true)
}

func hasAPICallContext(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(apiCallContextKey{}).(bool)
	return v
}

// apiParentSampler ensures only spans that are part of an API call (either the API
// call root span or a child of an API call) are sampled, while dropping GCP
// tracing and monitoring export spans.
type apiParentSampler struct{}

func (apiParentSampler) ShouldSample(p sdktrace.SamplingParameters) sdktrace.SamplingResult {
	traceState := trace.SpanContextFromContext(p.ParentContext).TraceState()
	if isExcludedExportSpan(p.Name, p.Attributes) {
		return sdktrace.SamplingResult{
			Decision:   sdktrace.Drop,
			Tracestate: traceState,
		}
	}
	if !hasAPICallContext(p.ParentContext) {
		return sdktrace.SamplingResult{
			Decision:   sdktrace.Drop,
			Tracestate: traceState,
		}
	}
	return sdktrace.SamplingResult{
		Decision:   sdktrace.RecordAndSample,
		Tracestate: traceState,
	}
}

func (apiParentSampler) Description() string {
	return "apiParentAndNoSelfExportSampler"
}

// filteringExporter drops any GCP tracing/monitoring export spans and any orphan
// spans that neither have a valid parent span nor are an API call root span.
type filteringExporter struct {
	inner sdktrace.SpanExporter
}

func (e *filteringExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	kept := make([]sdktrace.ReadOnlySpan, 0, len(spans))
	for _, s := range spans {
		if isExcludedExportSpan(s.Name(), s.Attributes()) {
			continue
		}
		if !s.Parent().IsValid() && !isAPIRootSpan(s) {
			continue
		}
		kept = append(kept, s)
	}
	if len(kept) == 0 {
		return nil
	}
	return e.inner.ExportSpans(ctx, kept)
}

func (e *filteringExporter) Shutdown(ctx context.Context) error {
	return e.inner.Shutdown(ctx)
}

func isAPIRootSpan(s sdktrace.ReadOnlySpan) bool {
	for _, attr := range s.Attributes() {
		if attr.Key == apiRootAttrKey && attr.Value.AsBool() {
			return true
		}
	}
	return false
}

var excludedExportSubstrings = []string{
	"cloudtrace.googleapis.com",
	"google.devtools.cloudtrace",
	"batchwritespans",
	"telemetry.googleapis.com",
	"monitoring.googleapis.com",
	"google.monitoring",
	"createtimeseries",
	"createservicetimeseries",
}

func isExcludedExportSpan(name string, attrs []attribute.KeyValue) bool {
	if matchesExcluded(name) {
		return true
	}
	for _, attr := range attrs {
		switch attr.Value.Type() {
		case attribute.STRING:
			if matchesExcluded(attr.Value.AsString()) {
				return true
			}
		case attribute.STRINGSLICE:
			for _, item := range attr.Value.AsStringSlice() {
				if matchesExcluded(item) {
					return true
				}
			}
		}
	}
	return false
}

func matchesExcluded(val string) bool {
	if val == "" {
		return false
	}
	lower := strings.ToLower(val)
	for _, sub := range excludedExportSubstrings {
		if strings.Contains(lower, sub) {
			return true
		}
	}
	return false
}

// isTracedAPIPath returns true for API, Git Smart HTTP, and MCP endpoints,
// excluding health checks (/healthz) and static SPA assets.
func isTracedAPIPath(path string) bool {
	return strings.HasPrefix(path, "/api/") ||
		strings.HasPrefix(path, "/git/") ||
		path == "/mcp" ||
		strings.HasPrefix(path, "/mcp/")
}

// GinMiddleware starts a server span for API requests (/api/*, /git/*, /mcp/*)
// and marks the request context as an API call so downstream spans inherit it as parent.
func GinMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path
		if !isTracedAPIPath(path) {
			c.Next()
			return
		}

		ctx := otel.GetTextMapPropagator().Extract(c.Request.Context(), propagation.HeaderCarrier(c.Request.Header))
		ctx = withAPICallContext(ctx)

		spanName := fmt.Sprintf("%s %s", c.Request.Method, path)
		ctx, span := otel.Tracer(tracerName).Start(ctx, spanName,
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(
				apiRootAttrKey.Bool(true),
				semconv.HTTPRequestMethodKey.String(c.Request.Method),
				semconv.URLPath(path),
			),
		)
		defer span.End()

		c.Request = c.Request.WithContext(ctx)
		c.Next()

		if route := c.FullPath(); route != "" {
			span.SetName(fmt.Sprintf("%s %s", c.Request.Method, route))
			span.SetAttributes(semconv.HTTPRoute(route))
		}

		status := c.Writer.Status()
		span.SetAttributes(semconv.HTTPResponseStatusCode(status))
		if status >= http.StatusInternalServerError {
			span.SetStatus(codes.Error, http.StatusText(status))
		}
		if len(c.Errors) > 0 {
			for _, ginErr := range c.Errors {
				span.RecordError(ginErr.Err)
			}
			span.SetStatus(codes.Error, c.Errors.String())
		}
	}
}
