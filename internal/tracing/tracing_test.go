package tracing

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func setupTestTracerProvider(t *testing.T) *tracetest.InMemoryExporter {
	t.Helper()
	exporter := tracetest.NewInMemoryExporter()
	tp := NewTracerProviderWithExporter(context.Background(), exporter, "jynko-git-server-test", "0.0.1")
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() {
		_ = tp.Shutdown(context.Background())
		otel.SetTracerProvider(prev)
	})
	return exporter
}

func TestInitDisabledIsNoop(t *testing.T) {
	shutdown, err := Init(context.Background(), Config{Enabled: false})
	if err != nil {
		t.Fatalf("expected no error when tracing disabled, got %v", err)
	}
	if err := shutdown(context.Background()); err != nil {
		t.Fatalf("expected no-op shutdown to succeed, got %v", err)
	}
}

func TestGinMiddlewareTracesAPIAndPropagatesParentToChildren(t *testing.T) {
	exporter := setupTestTracerProvider(t)
	gin.SetMode(gin.TestMode)

	r := gin.New()
	r.Use(GinMiddleware())
	r.GET("/api/v1/repos/:owner/:repo", func(c *gin.Context) {
		_, child := otel.Tracer("test").Start(c.Request.Context(), "firestore.GetRepository")
		child.End()
		c.Status(http.StatusOK)
	})
	r.GET("/healthz", func(c *gin.Context) {
		_, child := otel.Tracer("test").Start(c.Request.Context(), "healthz.Check")
		child.End()
		c.Status(http.StatusOK)
	})

	// 1. API call should produce root API span + child span with API span as parent.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/repos/admin/demo", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	// 2. /healthz should not be traced at all.
	hReq := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	hRec := httptest.NewRecorder()
	r.ServeHTTP(hRec, hReq)
	if hRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /healthz, got %d", hRec.Code)
	}

	if tp, ok := otel.GetTracerProvider().(*sdktrace.TracerProvider); ok {
		if err := tp.ForceFlush(context.Background()); err != nil {
			t.Fatalf("force flush: %v", err)
		}
	}

	spans := exporter.GetSpans()
	if len(spans) != 2 {
		t.Fatalf("expected 2 exported spans (API root + child), got %d: %+v", len(spans), spans)
	}

	var apiSpan, childSpan *tracetest.SpanStub
	for i := range spans {
		switch spans[i].Name {
		case "GET /api/v1/repos/:owner/:repo":
			apiSpan = &spans[i]
		case "firestore.GetRepository":
			childSpan = &spans[i]
		}
	}
	if apiSpan == nil {
		t.Fatalf("expected API root span 'GET /api/v1/repos/:owner/:repo'")
	}
	if childSpan == nil {
		t.Fatalf("expected child span 'firestore.GetRepository'")
	}
	if childSpan.Parent.SpanID() != apiSpan.SpanContext.SpanID() {
		t.Fatalf("expected child span parent %s to match API span %s", childSpan.Parent.SpanID(), apiSpan.SpanContext.SpanID())
	}
}

func TestOrphanSpansWithoutAPICallParentAreDropped(t *testing.T) {
	exporter := setupTestTracerProvider(t)

	// Background span without an API call context must be dropped.
	_, orphan := otel.Tracer("test").Start(context.Background(), "background.SyncTask")
	orphan.End()

	if tp, ok := otel.GetTracerProvider().(*sdktrace.TracerProvider); ok {
		_ = tp.ForceFlush(context.Background())
	}
	if got := exporter.GetSpans(); len(got) != 0 {
		t.Fatalf("expected 0 spans for orphan background task, got %d", len(got))
	}
}

func TestGCPTracingAndMonitoringExportSpansAreExcluded(t *testing.T) {
	exporter := setupTestTracerProvider(t)
	gin.SetMode(gin.TestMode)

	r := gin.New()
	r.Use(GinMiddleware())
	r.GET("/api/v1/me", func(c *gin.Context) {
		ctx := c.Request.Context()

		// Simulate Cloud Trace export span created inside request context.
		_, traceExportSpan := otel.Tracer("otelgrpc").Start(ctx, "google.devtools.cloudtrace.v2.TraceService/BatchWriteSpans",
			trace.WithAttributes(attribute.String("rpc.service", "google.devtools.cloudtrace.v2.TraceService")),
		)
		traceExportSpan.End()

		// Simulate Cloud Monitoring export span created inside request context.
		_, monitoringExportSpan := otel.Tracer("otelgrpc").Start(ctx, "google.monitoring.v3.MetricService/CreateTimeSeries",
			trace.WithAttributes(attribute.String("server.address", "monitoring.googleapis.com")),
		)
		monitoringExportSpan.End()

		// Normal child span should still be kept.
		_, okSpan := otel.Tracer("test").Start(ctx, "auth.Verify")
		okSpan.End()

		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if tp, ok := otel.GetTracerProvider().(*sdktrace.TracerProvider); ok {
		_ = tp.ForceFlush(context.Background())
	}

	spans := exporter.GetSpans()
	if len(spans) != 2 {
		t.Fatalf("expected 2 spans (API root + auth.Verify), got %d", len(spans))
	}
	for _, s := range spans {
		if isExcludedExportSpan(s.Name, s.Attributes) {
			t.Fatalf("excluded export span leaked into exporter: %s", s.Name)
		}
	}
}
