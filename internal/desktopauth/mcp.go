package desktopauth

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultServerHost is the optional default hostname for jynko Git Server,
// injectable at build time via -ldflags:
//
//	-X github.com/gabihodoroaga/jynko-git-server/internal/desktopauth.DefaultServerHost=...
var DefaultServerHost = ""

// MCPBridgeOptions configures the `jynko mcp` stdio-to-Streamable-HTTP IAP proxy.
type MCPBridgeOptions struct {
	EndpointURL string
	HTTPClient  *http.Client
	TokenGetter func(ctx context.Context, forceRefresh bool) (string, error)
	In          io.Reader
	Out         io.Writer
	ErrOut      io.Writer
}

// ResolveMCPURL builds and validates the target `/mcp` HTTP(S) endpoint from `--url` or `--host`.
func ResolveMCPURL(rawURL, rawHost string) (string, error) {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		host := strings.TrimSpace(rawHost)
		if host == "" {
			host = strings.TrimSpace(DefaultServerHost)
		}
		if host == "" {
			return "", errors.New("MCP server host is not configured: pass --host, --url, or set JYNKO_HOST")
		}
		if strings.HasPrefix(host, "http://") || strings.HasPrefix(host, "https://") {
			u = strings.TrimRight(host, "/") + "/mcp"
		} else {
			scheme := "https"
			if strings.HasPrefix(host, "localhost:") || host == "localhost" || strings.HasPrefix(host, "127.0.0.1:") || host == "127.0.0.1" {
				scheme = "http"
			}
			u = fmt.Sprintf("%s://%s/mcp", scheme, strings.TrimRight(host, "/"))
		}
	}

	parsed, err := url.Parse(u)
	if err != nil {
		return "", fmt.Errorf("invalid MCP endpoint URL %q: %w", u, err)
	}
	if (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
		return "", fmt.Errorf("unsupported MCP endpoint URL %q: expected http:// or https:// host", u)
	}
	if parsed.Path == "" || parsed.Path == "/" {
		parsed.Path = "/mcp"
	}
	return parsed.String(), nil
}

// RunMCPStdioBridge runs a non-expiring MCP `stdio` <-> Streamable HTTP (`/mcp`) proxy.
// On every JSON-RPC request from the local IDE/agent (`stdin`), it attaches a fresh Google OIDC ID token
// (`Authorization: Bearer <id_token>`) and forwards the message to Google Cloud IAP, automatically
// refreshing tokens when expired or upon a 401/302 challenge.
func RunMCPStdioBridge(ctx context.Context, opts MCPBridgeOptions) error {
	if strings.TrimSpace(opts.EndpointURL) == "" {
		return errors.New("MCP endpoint URL is required")
	}
	if opts.In == nil || opts.Out == nil {
		return errors.New("MCP stdio bridge requires non-nil In and Out streams")
	}
	errOut := opts.ErrOut
	if errOut == nil {
		errOut = io.Discard
	}

	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{
			Timeout: 120 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}

	tokenGetter := opts.TokenGetter
	if tokenGetter == nil {
		tokenGetter = func(ctx context.Context, forceRefresh bool) (string, error) {
			if forceRefresh {
				return ForceRefreshIDToken(ctx)
			}
			return GetValidIDToken(ctx)
		}
	}

	reader := bufio.NewReaderSize(opts.In, 64*1024)
	outWriter := bufio.NewWriter(opts.Out)
	var sessionID string

	for {
		if err := ctx.Err(); err != nil {
			return nil
		}

		payload, useContentLength, err := readMCPStdioMessage(reader)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("read MCP stdin message: %w", err)
		}
		if len(payload) == 0 {
			continue
		}

		respBytes, statusCode, newSessionID, callErr := forwardMCPRequestWithRetry(ctx, client, opts.EndpointURL, payload, sessionID, tokenGetter)
		if newSessionID != "" {
			sessionID = newSessionID
		}

		if callErr != nil {
			_, _ = fmt.Fprintf(errOut, "jynko mcp: %v\n", callErr)
			if errResp, ok := buildJSONRPCErrorForPayload(payload, -32000, callErr.Error()); ok {
				if writeErr := writeMCPStdioMessage(outWriter, errResp, useContentLength); writeErr != nil {
					return writeErr
				}
			}
			continue
		}

		if statusCode == http.StatusAccepted || len(bytes.TrimSpace(respBytes)) == 0 {
			// JSON-RPC notifications (e.g. `notifications/initialized`) have no response body.
			continue
		}

		if statusCode < 200 || statusCode >= 300 {
			msg := fmt.Sprintf("MCP server returned HTTP %d: %s", statusCode, truncateErrorBody(respBytes, 300))
			_, _ = fmt.Fprintf(errOut, "jynko mcp: %s\n", msg)
			if errResp, ok := buildJSONRPCErrorForPayload(payload, -32000, msg); ok {
				if writeErr := writeMCPStdioMessage(outWriter, errResp, useContentLength); writeErr != nil {
					return writeErr
				}
			}
			continue
		}

		if writeErr := writeMCPStdioMessage(outWriter, respBytes, useContentLength); writeErr != nil {
			return writeErr
		}
	}
}

func forwardMCPRequestWithRetry(
	ctx context.Context,
	client *http.Client,
	endpointURL string,
	payload []byte,
	sessionID string,
	tokenGetter func(ctx context.Context, forceRefresh bool) (string, error),
) ([]byte, int, string, error) {
	token, err := tokenGetter(ctx, false)
	if err != nil {
		return nil, 0, "", fmt.Errorf("authentication required (%v)", err)
	}

	respBytes, status, newSession, err := sendSingleMCPHTTP(ctx, client, endpointURL, payload, token, sessionID)
	if err != nil {
		return nil, 0, "", err
	}

	// If IAP rejected the cached token due to clock skew or early expiry (401 or 302/307 login redirect),
	// force-refresh the OIDC ID token once and retry transparently.
	if status == http.StatusUnauthorized || status == http.StatusFound || status == http.StatusTemporaryRedirect {
		refreshedToken, refreshErr := tokenGetter(ctx, true)
		if refreshErr != nil {
			return nil, 0, "", fmt.Errorf("IAP token refresh failed after HTTP %d: %w", status, refreshErr)
		}
		respBytes, status, newSession, err = sendSingleMCPHTTP(ctx, client, endpointURL, payload, refreshedToken, sessionID)
		if err != nil {
			return nil, 0, "", err
		}
		if status == http.StatusFound || status == http.StatusTemporaryRedirect {
			return nil, 0, "", fmt.Errorf("Google Cloud IAP rejected the OIDC token with redirect (%d): verify your OAuth client ID is listed in IAP programmatic_clients and run 'jynko login'", status)
		}
	}

	return respBytes, status, newSession, nil
}

func sendSingleMCPHTTP(
	ctx context.Context,
	client *http.Client,
	endpointURL string,
	payload []byte,
	bearerToken string,
	sessionID string,
) ([]byte, int, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, bytes.NewReader(payload))
	if err != nil {
		return nil, 0, "", fmt.Errorf("create HTTP request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	if strings.TrimSpace(bearerToken) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(bearerToken))
	}
	if sessionID != "" {
		req.Header.Set("Mcp-Session-Id", sessionID)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, "", fmt.Errorf("POST %s: %w", endpointURL, err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, "", fmt.Errorf("read MCP response body: %w", err)
	}
	return body, resp.StatusCode, strings.TrimSpace(resp.Header.Get("Mcp-Session-Id")), nil
}

// readMCPStdioMessage reads either a newline-delimited JSON message (`{...}\n` / `[...]\n`)
// or a `Content-Length: N\r\n\r\n<payload>` framed message without any line-length cap.
func readMCPStdioMessage(r *bufio.Reader) ([]byte, bool, error) {
	for {
		line, err := r.ReadBytes('\n')
		if err != nil && len(line) == 0 {
			return nil, false, err
		}
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			if err != nil {
				return nil, false, err
			}
			continue
		}

		// Check for LSP-style `Content-Length:` header framing
		lower := strings.ToLower(string(trimmed))
		if strings.HasPrefix(lower, "content-length:") {
			valStr := strings.TrimSpace(string(trimmed)[len("content-length:"):])
			contentLen, parseErr := strconv.Atoi(valStr)
			if parseErr != nil || contentLen < 0 || contentLen > 64*1024*1024 {
				return nil, true, fmt.Errorf("invalid Content-Length %q", valStr)
			}
			// Consume remaining headers up to blank line
			for {
				hdrLine, hdrErr := r.ReadBytes('\n')
				if hdrErr != nil {
					return nil, true, hdrErr
				}
				if len(bytes.TrimSpace(hdrLine)) == 0 {
					break
				}
			}
			buf := make([]byte, contentLen)
			if _, readErr := io.ReadFull(r, buf); readErr != nil {
				return nil, true, readErr
			}
			return bytes.TrimSpace(buf), true, nil
		}

		return trimmed, false, nil
	}
}

func writeMCPStdioMessage(w *bufio.Writer, rawJSON []byte, useContentLength bool) error {
	var compactBuf bytes.Buffer
	outBytes := bytes.TrimSpace(rawJSON)
	if err := json.Compact(&compactBuf, outBytes); err == nil {
		outBytes = compactBuf.Bytes()
	}

	if useContentLength {
		if _, err := fmt.Fprintf(w, "Content-Length: %d\r\n\r\n", len(outBytes)); err != nil {
			return err
		}
		if _, err := w.Write(outBytes); err != nil {
			return err
		}
		return w.Flush()
	}

	if _, err := w.Write(outBytes); err != nil {
		return err
	}
	if err := w.WriteByte('\n'); err != nil {
		return err
	}
	return w.Flush()
}

func buildJSONRPCErrorForPayload(payload []byte, code int, message string) ([]byte, bool) {
	trimmed := bytes.TrimSpace(payload)
	if len(trimmed) == 0 {
		return nil, false
	}

	type rpcEnvelope struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	type rpcErrObj struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	type rpcErrResp struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Error   rpcErrObj       `json:"error"`
	}

	if trimmed[0] == '[' {
		var batch []rpcEnvelope
		if err := json.Unmarshal(trimmed, &batch); err != nil {
			return nil, false
		}
		var resps []rpcErrResp
		for _, item := range batch {
			if len(item.ID) == 0 || (string(item.ID) == "null" && strings.HasPrefix(item.Method, "notifications/")) {
				continue
			}
			resps = append(resps, rpcErrResp{
				JSONRPC: "2.0",
				ID:      item.ID,
				Error:   rpcErrObj{Code: code, Message: message},
			})
		}
		if len(resps) == 0 {
			return nil, false
		}
		out, err := json.Marshal(resps)
		return out, err == nil
	}

	var single rpcEnvelope
	if err := json.Unmarshal(trimmed, &single); err != nil {
		return nil, false
	}
	if len(single.ID) == 0 || (string(single.ID) == "null" && strings.HasPrefix(single.Method, "notifications/")) {
		return nil, false
	}
	out, err := json.Marshal(rpcErrResp{
		JSONRPC: "2.0",
		ID:      single.ID,
		Error:   rpcErrObj{Code: code, Message: message},
	})
	return out, err == nil
}

func truncateErrorBody(b []byte, maxLen int) string {
	s := strings.TrimSpace(string(b))
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
