package logging

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"testing"
)

func TestGCPLoggerStructuredOutputAndTraceCorrelation(t *testing.T) {
	var buf bytes.Buffer
	logger := NewGCPLogger(&buf, "my-gcp-project", slog.LevelDebug)

	req := httptest.NewRequest("GET", "/api/v1/repos", nil)
	req.Header.Set("X-Cloud-Trace-Context", "105445aa7843bc8bf206b12000100000/1;o=1")
	ctx := WithRequestTrace(context.Background(), req, "my-gcp-project")

	logger.WarnContext(ctx, "slow repository hydration", slog.String("repoId", "admin__test-repo"))

	var entry map[string]any
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("unmarshal log json: %v\nraw: %s", err, buf.String())
	}

	if got := entry["severity"]; got != "WARNING" {
		t.Fatalf("expected severity=WARNING, got %v", got)
	}
	if got := entry["message"]; got != "slow repository hydration" {
		t.Fatalf("expected message='slow repository hydration', got %v", got)
	}
	if _, ok := entry["timestamp"].(string); !ok {
		t.Fatalf("expected RFC3339Nano timestamp string, got %v", entry["timestamp"])
	}
	if got := entry["logging.googleapis.com/trace"]; got != "projects/my-gcp-project/traces/105445aa7843bc8bf206b12000100000" {
		t.Fatalf("unexpected trace field: %v", got)
	}
	if got := entry["logging.googleapis.com/spanId"]; got != "1" {
		t.Fatalf("unexpected spanId field: %v", got)
	}
	if got := entry["logging.googleapis.com/trace_sampled"]; got != true {
		t.Fatalf("unexpected trace_sampled field: %v", got)
	}
	srcLoc, ok := entry["logging.googleapis.com/sourceLocation"].(map[string]any)
	if !ok || srcLoc["file"] == "" || srcLoc["line"] == "" {
		t.Fatalf("expected logging.googleapis.com/sourceLocation object, got %v", entry["logging.googleapis.com/sourceLocation"])
	}
}
