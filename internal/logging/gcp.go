package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel/trace"
)

// LevelCritical maps to Google Cloud Logging's CRITICAL severity (above ERROR).
const LevelCritical = slog.Level(12)

type traceContextKey struct{}

// TraceInfo holds parsed Google Cloud `X-Cloud-Trace-Context` metadata.
type TraceInfo struct {
	Trace        string
	SpanID       string
	TraceSampled bool
}

// SourceLocation matches Google Cloud Logging's `logging.googleapis.com/sourceLocation` schema.
type SourceLocation struct {
	File     string `json:"file,omitempty"`
	Line     string `json:"line,omitempty"`
	Function string `json:"function,omitempty"`
}

// HTTPRequestPayload matches Google Cloud Logging's `httpRequest` structured log field.
type HTTPRequestPayload struct {
	RequestMethod string `json:"requestMethod,omitempty"`
	RequestURL    string `json:"requestUrl,omitempty"`
	Protocol      string `json:"protocol,omitempty"`
	Status        int    `json:"status,omitempty"`
	ResponseSize  string `json:"responseSize,omitempty"`
	UserAgent     string `json:"userAgent,omitempty"`
	RemoteIP      string `json:"remoteIp,omitempty"`
	Referer       string `json:"referer,omitempty"`
	Latency       string `json:"latency,omitempty"`
}

// ParseLevel converts a string ("DEBUG", "INFO", "WARN", "WARNING", "ERROR", "CRITICAL") into a slog.Level.
func ParseLevel(raw string) slog.Level {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "DEBUG":
		return slog.LevelDebug
	case "WARN", "WARNING":
		return slog.LevelWarn
	case "ERROR":
		return slog.LevelError
	case "CRITICAL", "FATAL":
		return LevelCritical
	default:
		return slog.LevelInfo
	}
}

// InitDefault initializes a GCP-structured JSON slog.Logger writing to os.Stdout and sets it as the process default.
func InitDefault(projectID string, level slog.Level) *slog.Logger {
	logger := NewGCPLogger(os.Stdout, projectID, level)
	slog.SetDefault(logger)
	return logger
}

// NewGCPLogger returns a `*slog.Logger` configured to emit JSON structured logs compatible with
// Google Cloud Logging (`severity`, `message`, `timestamp`, `logging.googleapis.com/sourceLocation`,
// `logging.googleapis.com/trace`, `logging.googleapis.com/spanId`, `logging.googleapis.com/trace_sampled`).
func NewGCPLogger(w io.Writer, projectID string, level slog.Level) *slog.Logger {
	if w == nil {
		w = os.Stdout
	}
	opts := &slog.HandlerOptions{
		AddSource: true,
		Level:     level,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) > 0 {
				return a
			}
			if err, ok := a.Value.Any().(error); ok && err != nil {
				return slog.String(a.Key, err.Error())
			}
			switch a.Key {
			case slog.TimeKey:
				if t, ok := a.Value.Any().(time.Time); ok {
					return slog.String("timestamp", t.UTC().Format(time.RFC3339Nano))
				}
				return slog.Attr{Key: "timestamp", Value: a.Value}

			case slog.LevelKey:
				lvl, ok := a.Value.Any().(slog.Level)
				if !ok {
					return slog.Attr{Key: "severity", Value: a.Value}
				}
				return slog.String("severity", gcpSeverity(lvl))

			case slog.MessageKey:
				return slog.Attr{Key: "message", Value: a.Value}

			case slog.SourceKey:
				if src, ok := a.Value.Any().(*slog.Source); ok && src != nil {
					return slog.Any("logging.googleapis.com/sourceLocation", SourceLocation{
						File:     src.File,
						Line:     strconv.Itoa(src.Line),
						Function: src.Function,
					})
				}
			}
			return a
		},
	}

	baseHandler := slog.NewJSONHandler(w, opts)
	return slog.New(&gcpContextHandler{
		inner:     baseHandler,
		projectID: strings.TrimSpace(projectID),
	})
}

func gcpSeverity(lvl slog.Level) string {
	switch {
	case lvl >= LevelCritical:
		return "CRITICAL"
	case lvl >= slog.LevelError:
		return "ERROR"
	case lvl >= slog.LevelWarn:
		return "WARNING"
	case lvl >= slog.LevelInfo:
		return "INFO"
	default:
		return "DEBUG"
	}
}

type gcpContextHandler struct {
	inner     slog.Handler
	projectID string
}

func (h *gcpContextHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h *gcpContextHandler) Handle(ctx context.Context, r slog.Record) error {
	if ctx != nil {
		if ti, ok := ctx.Value(traceContextKey{}).(TraceInfo); ok && ti.Trace != "" {
			r.AddAttrs(slog.String("logging.googleapis.com/trace", ti.Trace))
			if ti.SpanID != "" {
				r.AddAttrs(slog.String("logging.googleapis.com/spanId", ti.SpanID))
			}
			r.AddAttrs(slog.Bool("logging.googleapis.com/trace_sampled", ti.TraceSampled))
		} else if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
			proj := strings.TrimSpace(h.projectID)
			if proj == "" {
				proj = "local-dev"
			}
			r.AddAttrs(
				slog.String("logging.googleapis.com/trace", fmt.Sprintf("projects/%s/traces/%s", proj, sc.TraceID().String())),
				slog.String("logging.googleapis.com/spanId", sc.SpanID().String()),
				slog.Bool("logging.googleapis.com/trace_sampled", sc.IsSampled()),
			)
		}
	}
	return h.inner.Handle(ctx, r)
}

func (h *gcpContextHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &gcpContextHandler{
		inner:     h.inner.WithAttrs(attrs),
		projectID: h.projectID,
	}
}

func (h *gcpContextHandler) WithGroup(name string) slog.Handler {
	return &gcpContextHandler{
		inner:     h.inner.WithGroup(name),
		projectID: h.projectID,
	}
}

// WithRequestTrace parses the `X-Cloud-Trace-Context` header (`TRACE_ID/SPAN_ID;o=1`) from `r`
// and attaches a `TraceInfo` to `ctx` so all downstream `slog.*Context` calls include GCP trace correlation.
func WithRequestTrace(ctx context.Context, r *http.Request, projectID string) context.Context {
	if r == nil {
		return ctx
	}
	raw := strings.TrimSpace(r.Header.Get("X-Cloud-Trace-Context"))
	if raw == "" {
		return ctx
	}
	ti := ParseCloudTraceHeader(raw, projectID)
	if ti.Trace == "" {
		return ctx
	}
	return context.WithValue(ctx, traceContextKey{}, ti)
}

// ParseCloudTraceHeader parses `TRACE_ID/SPAN_ID;o=TRACE_TRUE` into a `TraceInfo`.
func ParseCloudTraceHeader(headerVal, projectID string) TraceInfo {
	headerVal = strings.TrimSpace(headerVal)
	if headerVal == "" {
		return TraceInfo{}
	}

	var sampled bool
	mainPart := headerVal
	if semi := strings.IndexByte(headerVal, ';'); semi >= 0 {
		mainPart = headerVal[:semi]
		opts := headerVal[semi+1:]
		if strings.Contains(opts, "o=1") {
			sampled = true
		}
	}

	traceID := mainPart
	spanID := ""
	if slash := strings.IndexByte(mainPart, '/'); slash >= 0 {
		traceID = mainPart[:slash]
		spanID = mainPart[slash+1:]
	}
	traceID = strings.TrimSpace(traceID)
	if traceID == "" {
		return TraceInfo{}
	}

	proj := strings.TrimSpace(projectID)
	if proj == "" {
		proj = "local-dev"
	}

	return TraceInfo{
		Trace:        fmt.Sprintf("projects/%s/traces/%s", proj, traceID),
		SpanID:       strings.TrimSpace(spanID),
		TraceSampled: sampled,
	}
}
