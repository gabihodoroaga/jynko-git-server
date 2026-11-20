package desktopauth

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

func makeTestJWT(claims map[string]interface{}) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	payloadBytes, _ := json.Marshal(claims)
	payload := base64.RawURLEncoding.EncodeToString(payloadBytes)
	signature := base64.RawURLEncoding.EncodeToString([]byte("dummy-signature"))
	return fmt.Sprintf("%s.%s.%s", header, payload, signature)
}

func TestParseIDTokenClaims(t *testing.T) {
	expTime := time.Now().Add(1 * time.Hour).Unix()
	validToken := makeTestJWT(map[string]interface{}{
		"email":          "alice@example.com",
		"email_verified": true,
		"aud":            "test-client-id.apps.googleusercontent.com",
		"sub":            "1234567890",
		"exp":            expTime,
		"iat":            time.Now().Unix(),
	})

	claims, err := ParseIDTokenClaims(validToken)
	if err != nil {
		t.Fatalf("unexpected error parsing valid token: %v", err)
	}

	if claims.Email != "alice@example.com" {
		t.Errorf("expected email alice@example.com, got %s", claims.Email)
	}
	if claims.Audience != "test-client-id.apps.googleusercontent.com" {
		t.Errorf("expected audience test-client-id.apps.googleusercontent.com, got %s", claims.Audience)
	}
	if claims.ExpiresAt != expTime {
		t.Errorf("expected exp %d, got %d", expTime, claims.ExpiresAt)
	}

	// Missing email
	noEmailToken := makeTestJWT(map[string]interface{}{
		"aud": "test-client-id",
	})
	if _, err := ParseIDTokenClaims(noEmailToken); err == nil {
		t.Errorf("expected error for token missing email claim, got nil")
	}

	// Malformed
	if _, err := ParseIDTokenClaims("invalid.jwt"); err == nil {
		t.Errorf("expected error for malformed JWT, got nil")
	}
}

func TestCredentialsPersistence(t *testing.T) {
	tmpDir := t.TempDir()
	origHome := os.Getenv("HOME")
	defer os.Setenv("HOME", origHome)
	os.Setenv("HOME", tmpDir)

	creds := &Credentials{
		ClientID:     "test-client-id.apps.googleusercontent.com",
		ClientSecret: "test-secret",
		RefreshToken: "test-refresh-token",
		IDToken:      "header.payload.sig",
		ExpiresAt:    time.Now().Add(1 * time.Hour).Truncate(time.Second),
		Email:        "bob@example.com",
	}

	if err := SaveCredentials(creds); err != nil {
		t.Fatalf("SaveCredentials failed: %v", err)
	}

	// Verify file permissions 0600
	path, err := CredentialsPath()
	if err != nil {
		t.Fatalf("CredentialsPath failed: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat credentials file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("expected permissions 0600, got %o", perm)
	}

	// Load
	loaded, err := LoadCredentials()
	if err != nil {
		t.Fatalf("LoadCredentials failed: %v", err)
	}
	if loaded.Email != creds.Email {
		t.Errorf("expected email %s, got %s", creds.Email, loaded.Email)
	}
	if loaded.ClientID != creds.ClientID {
		t.Errorf("expected client ID %s, got %s", creds.ClientID, loaded.ClientID)
	}
	if loaded.RefreshToken != creds.RefreshToken {
		t.Errorf("expected refresh token %s, got %s", creds.RefreshToken, loaded.RefreshToken)
	}

	// Delete
	if err := DeleteCredentials(); err != nil {
		t.Fatalf("DeleteCredentials failed: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("expected file to be deleted, got %v", err)
	}
}

func TestHandleCredentialHelperStoreErase(t *testing.T) {
	ctx := context.Background()
	var out bytes.Buffer

	// store and erase should be no-ops
	if err := HandleCredentialHelper(ctx, "store", strings.NewReader(""), &out); err != nil {
		t.Errorf("HandleCredentialHelper store returned error: %v", err)
	}
	if err := HandleCredentialHelper(ctx, "erase", strings.NewReader(""), &out); err != nil {
		t.Errorf("HandleCredentialHelper erase returned error: %v", err)
	}

	// invalid action
	if err := HandleCredentialHelper(ctx, "invalid", strings.NewReader(""), &out); err == nil {
		t.Errorf("expected error for invalid action, got nil")
	}
}

func TestLoginRequiresConfiguredClientID(t *testing.T) {
	origID := DefaultClientID
	origSecret := DefaultClientSecret
	defer func() {
		DefaultClientID = origID
		DefaultClientSecret = origSecret
	}()

	// Ensure defaults are empty in source by default
	if DefaultClientID != "" || DefaultClientSecret != "" {
		t.Fatalf("expected DefaultClientID and DefaultClientSecret to be empty in source, got %q / %q", DefaultClientID, DefaultClientSecret)
	}

	_, err := Login(context.Background(), LoginOptions{})
	if err == nil {
		t.Fatalf("expected Login with empty ClientID to fail, got nil")
	}
	if !strings.Contains(err.Error(), "OAuth client ID is not configured") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestParseGitRemoteArgsAndEnv(t *testing.T) {
	cleanURL, scope, execArgs, err := ParseGitRemoteArgs([]string{
		"origin",
		"jynko::https://jynko-git-server-prd-32362200361.europe-west3.run.app/git/gabriel/test.git",
	})
	if err != nil {
		t.Fatalf("ParseGitRemoteArgs failed: %v", err)
	}
	if cleanURL != "https://jynko-git-server-prd-32362200361.europe-west3.run.app/git/gabriel/test.git" {
		t.Errorf("unexpected cleanURL: %s", cleanURL)
	}
	if scope != "https://jynko-git-server-prd-32362200361.europe-west3.run.app/" {
		t.Errorf("unexpected originScope: %s", scope)
	}
	if len(execArgs) != 2 || execArgs[0] != "origin" || execArgs[1] != cleanURL {
		t.Errorf("unexpected execArgs: %#v", execArgs)
	}

	// Reject non-HTTP(S) schemes
	if _, _, _, err := ParseGitRemoteArgs([]string{"origin", "ssh://git@example.com/repo.git"}); err == nil {
		t.Errorf("expected error for ssh scheme, got nil")
	}

	// BuildGitRemoteEnv preserves existing GIT_CONFIG_COUNT and GIT_CONFIG_PARAMETERS
	baseEnv := []string{
		"PATH=/usr/bin",
		"GIT_CONFIG_PARAMETERS='http.postBuffer'='524288000'",
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=custom.foo",
		"GIT_CONFIG_VALUE_0=bar",
	}
	env := BuildGitRemoteEnv(baseEnv, scope, "fresh-jwt-token")
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "GIT_CONFIG_KEY_0=custom.foo") {
		t.Errorf("expected existing GIT_CONFIG_KEY_0 preserved, got:\n%s", joined)
	}
	if !strings.Contains(joined, "GIT_CONFIG_KEY_1=http.https://jynko-git-server-prd-32362200361.europe-west3.run.app/.extraHeader") {
		t.Errorf("expected host-scoped extraHeader key at index 1, got:\n%s", joined)
	}
	if !strings.Contains(joined, "GIT_CONFIG_VALUE_1=Authorization: Bearer fresh-jwt-token") {
		t.Errorf("expected Bearer token value at index 1, got:\n%s", joined)
	}
	if !strings.Contains(joined, "GIT_CONFIG_COUNT=2") {
		t.Errorf("expected GIT_CONFIG_COUNT=2, got:\n%s", joined)
	}

	// Duplicate header prevention when -c http.extraHeader="Authorization: Bearer ..." was already passed
	dupEnv := []string{
		"GIT_CONFIG_PARAMETERS='http.extraHeader'='Authorization: Bearer manual-token'",
	}
	envNoDup := BuildGitRemoteEnv(dupEnv, scope, "fresh-jwt-token")
	if strings.Contains(strings.Join(envNoDup, "\n"), "GIT_CONFIG_COUNT=") {
		t.Errorf("expected BuildGitRemoteEnv to skip duplicate Authorization injection when already present in GIT_CONFIG_PARAMETERS")
	}
}

func TestHandleCredentialHelperCapabilities(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)

	err := SaveCredentials(&Credentials{
		ClientID:     "test-client",
		RefreshToken: "refresh-tok",
		IDToken:      "cached-valid-id-token",
		ExpiresAt:    time.Now().Add(30 * time.Minute),
		Email:        "alice@example.com",
	})
	if err != nil {
		t.Fatalf("SaveCredentials: %v", err)
	}

	var out bytes.Buffer
	stdin := "protocol=https\nhost=jynko.example.com\ncapability[]=authtype\n\n"
	if err := HandleCredentialHelper(context.Background(), "get", strings.NewReader(stdin), &out); err != nil {
		t.Fatalf("HandleCredentialHelper get: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "capability[]=authtype\nauthtype=bearer\ncredential=cached-valid-id-token\n") {
		t.Errorf("unexpected credential helper output:\n%s", got)
	}
}

func TestSetupGitConfigGlobalAndLocalCleansStaleBearerHeader(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmpHome, ".config"))

	// Create a dummy self binary so EnsureRemoteHelperInstalled links git-remote-jynko next to it
	binDir := filepath.Join(tmpHome, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir binDir: %v", err)
	}
	selfBin := filepath.Join(binDir, "jynko")
	if runtime.GOOS == "windows" {
		selfBin += ".exe"
	}
	if err := os.WriteFile(selfBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write dummy jynko: %v", err)
	}

	// Global setup
	err := SetupGitConfigWithOptions(SetupGitOptions{
		Host:        "https://jynko-git-server-prd-32362200361.europe-west3.run.app/r/gabriel/test",
		Local:       false,
		SelfExePath: selfBin,
	})
	if err != nil {
		t.Fatalf("SetupGitConfigWithOptions global failed: %v", err)
	}

	helperName := "git-remote-jynko"
	if runtime.GOOS == "windows" {
		helperName = "git-remote-jynko.exe"
	}
	if _, err := os.Stat(filepath.Join(binDir, helperName)); err != nil {
		t.Errorf("expected %s to be created in %s: %v", helperName, binDir, err)
	}

	out, err := exec.Command("git", "config", "--global", "--get", "url.jynko::https://jynko-git-server-prd-32362200361.europe-west3.run.app/.insteadOf").Output()
	if err != nil {
		t.Fatalf("expected global insteadOf config to be set: %v", err)
	}
	if strings.TrimSpace(string(out)) != "https://jynko-git-server-prd-32362200361.europe-west3.run.app/" {
		t.Errorf("unexpected insteadOf value: %q", string(out))
	}

	// Local repository setup with stale static Bearer header cleanup + origin host auto-detection
	repoDir := filepath.Join(tmpHome, "sample-repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatalf("mkdir repoDir: %v", err)
	}
	if out, err := exec.Command("git", "-C", repoDir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %s: %v", string(out), err)
	}
	if out, err := exec.Command("git", "-C", repoDir, "remote", "add", "origin", "https://local-jynko.example.com/git/gabriel/demo.git").CombinedOutput(); err != nil {
		t.Fatalf("git remote add: %s: %v", string(out), err)
	}
	// Seed a stale expired Bearer token + a custom header that should survive
	_ = exec.Command("git", "-C", repoDir, "config", "--add", "http.extraHeader", "Authorization: Bearer expired-1hr-jwt").Run()
	_ = exec.Command("git", "-C", repoDir, "config", "--add", "http.extraHeader", "X-Custom-Trace: keep").Run()

	origWD, _ := os.Getwd()
	defer func() { _ = os.Chdir(origWD) }()
	if err := os.Chdir(repoDir); err != nil {
		t.Fatalf("chdir repoDir: %v", err)
	}

	err = SetupGitConfigWithOptions(SetupGitOptions{
		Local:       true,
		SelfExePath: selfBin,
	})
	if err != nil {
		t.Fatalf("SetupGitConfigWithOptions local failed: %v", err)
	}

	localOut, err := exec.Command("git", "-C", repoDir, "config", "--local", "--get", "url.jynko::https://local-jynko.example.com/.insteadOf").Output()
	if err != nil || strings.TrimSpace(string(localOut)) != "https://local-jynko.example.com/" {
		t.Errorf("expected local insteadOf auto-detected from origin, got %q (err=%v)", string(localOut), err)
	}

	headersOut, _ := exec.Command("git", "-C", repoDir, "config", "--local", "--get-all", "http.extraHeader").Output()
	headers := strings.TrimSpace(string(headersOut))
	if strings.Contains(headers, "expired-1hr-jwt") {
		t.Errorf("expected stale Bearer token to be removed, got: %s", headers)
	}
	if headers != "X-Custom-Trace: keep" {
		t.Errorf("expected non-auth custom header to remain intact, got: %q", headers)
	}
}

type mockRoundTripper func(*http.Request) (*http.Response, error)

func (f mockRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestMCPStdioBridgeAutoRefreshNotificationsAndLargePayloads(t *testing.T) {
	ctx := context.Background()

	// 1. Verify ResolveMCPURL defaults & localhost handling
	u, err := ResolveMCPURL("", "")
	if err != nil || u != "https://"+DefaultServerHost+"/mcp" {
		t.Fatalf("unexpected default ResolveMCPURL: %q (err=%v)", u, err)
	}
	localU, err := ResolveMCPURL("", "localhost:8084")
	if err != nil || localU != "http://localhost:8084/mcp" {
		t.Fatalf("unexpected localhost ResolveMCPURL: %q (err=%v)", localU, err)
	}

	// 2. Test full NDJSON session: initialize -> notifications/initialized (202) -> stale 401 auto-refresh -> >100KB payload
	largeBlob := strings.Repeat("A", 120*1024)
	var seenSessionIDs []string
	var forceRefreshCount int
	currentToken := "stale-cached-jwt"

	httpClient := &http.Client{
		Transport: mockRoundTripper(func(r *http.Request) (*http.Response, error) {
			if r.Header.Get("X-Requested-With") != "XMLHttpRequest" {
				t.Errorf("expected X-Requested-With: XMLHttpRequest")
			}
			seenSessionIDs = append(seenSessionIDs, r.Header.Get("Mcp-Session-Id"))

			if r.Header.Get("Authorization") != "Bearer fresh-refreshed-jwt" {
				return &http.Response{
					StatusCode: http.StatusUnauthorized,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("expired token")),
				}, nil
			}

			bodyBytes, _ := io.ReadAll(r.Body)
			var rpc struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			_ = json.Unmarshal(bodyBytes, &rpc)

			hdr := make(http.Header)
			switch rpc.Method {
			case "initialize":
				hdr.Set("Mcp-Session-Id", "sess-123")
				// Pretty-printed multiline JSON from server to verify bridge compacts onto 1 NDJSON line!
				resp := "{\n  \"jsonrpc\": \"2.0\",\n  \"id\": 1,\n  \"result\": {\"protocolVersion\": \"2025-03-26\"}\n}\n"
				return &http.Response{StatusCode: http.StatusOK, Header: hdr, Body: io.NopCloser(strings.NewReader(resp))}, nil
			case "notifications/initialized":
				return &http.Response{StatusCode: http.StatusAccepted, Header: hdr, Body: io.NopCloser(strings.NewReader(""))}, nil
			case "tools/call":
				if !bytes.Contains(bodyBytes, []byte(largeBlob)) {
					t.Errorf("expected >100KB payload to arrive intact without scanner truncation")
				}
				resp := fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"result":{"size":%d}}`, len(bodyBytes))
				return &http.Response{StatusCode: http.StatusOK, Header: hdr, Body: io.NopCloser(strings.NewReader(resp))}, nil
			default:
				return &http.Response{StatusCode: http.StatusBadRequest, Header: hdr, Body: io.NopCloser(strings.NewReader("unknown"))}, nil
			}
		}),
	}

	inputStream := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"blob":%q}}`, largeBlob),
	}, "\n") + "\n"

	var stdout, stderr bytes.Buffer
	err = RunMCPStdioBridge(ctx, MCPBridgeOptions{
		EndpointURL: "https://example.run.app/mcp",
		HTTPClient:  httpClient,
		TokenGetter: func(_ context.Context, forceRefresh bool) (string, error) {
			if forceRefresh {
				forceRefreshCount++
				currentToken = "fresh-refreshed-jwt"
			}
			return currentToken, nil
		},
		In:     strings.NewReader(inputStream),
		Out:    &stdout,
		ErrOut: &stderr,
	})
	if err != nil {
		t.Fatalf("RunMCPStdioBridge failed: %v (stderr=%s)", err, stderr.String())
	}

	if forceRefreshCount != 1 {
		t.Fatalf("expected exactly 1 silent forceRefresh after initial 401, got %d", forceRefreshCount)
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected exactly 2 NDJSON response lines (initialize + tools/call, skipping notification), got %d: %q", len(lines), stdout.String())
	}
	if !strings.Contains(lines[0], `"protocolVersion":"2025-03-26"`) {
		t.Errorf("unexpected line 0: %s", lines[0])
	}
	if !strings.Contains(lines[1], `"id":2`) {
		t.Errorf("unexpected line 1: %s", lines[1])
	}
	if len(seenSessionIDs) < 3 || seenSessionIDs[2] != "sess-123" {
		t.Errorf("expected Mcp-Session-Id sess-123 to be forwarded after initialize, got %v", seenSessionIDs)
	}

	// 3. Test unauthenticated state (`jynko login` not run yet) returns structured JSON-RPC error instead of hanging
	var unauthOut, unauthErr bytes.Buffer
	err = RunMCPStdioBridge(ctx, MCPBridgeOptions{
		EndpointURL: "https://example.run.app/mcp",
		HTTPClient:  httpClient,
		TokenGetter: func(_ context.Context, _ bool) (string, error) {
			return "", errors.New("not logged in: run 'jynko login' first")
		},
		In:     strings.NewReader(`{"jsonrpc":"2.0","id":99,"method":"tools/list"}` + "\n"),
		Out:    &unauthOut,
		ErrOut: &unauthErr,
	})
	if err != nil {
		t.Fatalf("RunMCPStdioBridge unauth returned fatal error: %v", err)
	}
	if !strings.Contains(unauthOut.String(), `"id":99`) || !strings.Contains(unauthOut.String(), "jynko login") {
		t.Fatalf("expected structured JSON-RPC error referencing 'jynko login', got %q", unauthOut.String())
	}

	// 4. Test Content-Length framing compatibility
	clPayload := `{"jsonrpc":"2.0","id":7,"method":"initialize"}`
	clInput := fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(clPayload), clPayload)
	var clOut bytes.Buffer
	err = RunMCPStdioBridge(ctx, MCPBridgeOptions{
		EndpointURL: "https://example.run.app/mcp",
		HTTPClient:  httpClient,
		TokenGetter: func(_ context.Context, _ bool) (string, error) {
			return "fresh-refreshed-jwt", nil
		},
		In:  strings.NewReader(clInput),
		Out: &clOut,
	})
	if err != nil {
		t.Fatalf("Content-Length bridge failed: %v", err)
	}
	if !strings.HasPrefix(clOut.String(), "Content-Length: ") {
		t.Fatalf("expected Content-Length framed reply, got %q", clOut.String())
	}
}

func TestBuildAuthCodeURLAccountChooserAndRevokeLogout(t *testing.T) {
	conf := &oauth2.Config{
		ClientID:    "test-client.apps.googleusercontent.com",
		Endpoint:    google.Endpoint,
		RedirectURL: "http://127.0.0.1:8085/callback",
		Scopes:      []string{"openid", "email"},
	}

	rawURL := BuildAuthCodeURL(conf, "csrf-state-123", "pkce-verifier-456", "alice@company.com")
	parsed, err := url.Parse(rawURL)
	if err != nil {
		t.Fatalf("url.Parse(BuildAuthCodeURL): %v", err)
	}
	q := parsed.Query()
	if q.Get("prompt") != "select_account consent" {
		t.Fatalf("expected prompt='select_account consent', got %q", q.Get("prompt"))
	}
	if q.Get("approval_prompt") != "" {
		t.Fatalf("expected legacy approval_prompt to be absent so it cannot conflict with prompt, got %q", q.Get("approval_prompt"))
	}
	if q.Get("login_hint") != "alice@company.com" {
		t.Fatalf("expected login_hint='alice@company.com', got %q", q.Get("login_hint"))
	}
	if q.Get("access_type") != "offline" {
		t.Fatalf("expected access_type='offline', got %q", q.Get("access_type"))
	}

	// Test RevokeAndDeleteCredentials revokes refresh token and deletes local file
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)

	var revokedTokens []string
	var shouldFailRevoke bool
	mockClient := &http.Client{
		Transport: mockRoundTripper(func(r *http.Request) (*http.Response, error) {
			if r.Method != http.MethodPost {
				return &http.Response{
					StatusCode: http.StatusMethodNotAllowed,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("")),
				}, nil
			}
			bodyBytes, _ := io.ReadAll(r.Body)
			vals, _ := url.ParseQuery(string(bodyBytes))
			revokedTokens = append(revokedTokens, vals.Get("token"))
			status := http.StatusOK
			if shouldFailRevoke {
				status = http.StatusBadGateway
			}
			return &http.Response{
				StatusCode: status,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("")),
			}, nil
		}),
	}

	if err := SaveCredentials(&Credentials{
		ClientID:     "test-client",
		RefreshToken: "refresh-token-xyz",
		IDToken:      "id.tok.sig",
		Email:        "alice@company.com",
		ExpiresAt:    time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("SaveCredentials: %v", err)
	}

	revoked, err := RevokeAndDeleteCredentials(context.Background(), GoogleRevokeEndpoint, mockClient)
	if err != nil {
		t.Fatalf("RevokeAndDeleteCredentials failed: %v", err)
	}
	if !revoked || len(revokedTokens) != 1 || revokedTokens[0] != "refresh-token-xyz" {
		t.Fatalf("expected refresh-token-xyz to be revoked, got revoked=%v tokens=%v", revoked, revokedTokens)
	}
	if _, loadErr := LoadCredentials(); loadErr == nil {
		t.Fatalf("expected local credentials file to be deleted after logout")
	}

	// Even if revocation endpoint fails (e.g. offline / 502), local credentials MUST still be deleted
	shouldFailRevoke = true
	if err := SaveCredentials(&Credentials{
		ClientID:     "test-client",
		RefreshToken: "refresh-token-offline",
		IDToken:      "id.tok.sig",
		Email:        "bob@company.com",
		ExpiresAt:    time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatalf("SaveCredentials: %v", err)
	}
	revoked, err = RevokeAndDeleteCredentials(context.Background(), GoogleRevokeEndpoint, mockClient)
	if err != nil {
		t.Fatalf("expected local DeleteCredentials to succeed even when revoke fails, got %v", err)
	}
	if revoked {
		t.Fatalf("expected revoked=false when endpoint returned 502")
	}
	if _, loadErr := LoadCredentials(); loadErr == nil {
		t.Fatalf("expected local credentials file to be deleted even when revoke fails")
	}
}

func TestGCEMetadataServerOIDCAuthFallbackCachingAndOverride(t *testing.T) {
	ctx := context.Background()
	ResetMetadataTokenCache()
	t.Cleanup(ResetMetadataTokenCache)

	var hitCount atomic.Int32
	metaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hitCount.Add(1)
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("Metadata-Flavor") != "Google" {
			http.Error(w, "missing Metadata-Flavor: Google header", http.StatusForbidden)
			return
		}
		if r.URL.Path != "/computeMetadata/v1/instance/service-accounts/default/identity" {
			http.Error(w, "unexpected path: "+r.URL.Path, http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("format") != "full" {
			http.Error(w, "missing format=full", http.StatusBadRequest)
			return
		}
		aud := r.URL.Query().Get("audience")
		if aud == "" {
			http.Error(w, "missing audience", http.StatusBadRequest)
			return
		}

		jwt := makeTestJWT(map[string]interface{}{
			"email":          "gke-agent@aparaturafiscala-178410.iam.gserviceaccount.com",
			"email_verified": true,
			"aud":            aud,
			"sub":            fmt.Sprintf("sa-token-%d", n),
			"exp":            time.Now().Add(45 * time.Minute).Unix(),
			"iat":            time.Now().Unix(),
		})
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(jwt))
	}))
	defer metaSrv.Close()

	// 1. Automatic fallback to GCE/GKE Metadata Server when ~/.config/jynko/auth.json does not exist
	emptyHome := t.TempDir()
	t.Setenv("HOME", emptyHome)
	t.Setenv("JYNKO_AUTH_MODE", "")
	// Test bare host:port form of GCE_METADATA_HOST
	t.Setenv("GCE_METADATA_HOST", strings.TrimPrefix(metaSrv.URL, "http://"))
	expectedAud := "/projects/32362200361/locations/europe-west3/services/jynko-git-server-dev"
	t.Setenv("JYNKO_IAP_AUDIENCE", expectedAud)
	t.Setenv("JYNKO_CLIENT_ID", "fallback-client-id.apps.googleusercontent.com")

	tok1, err := GetValidIDToken(ctx)
	if err != nil {
		t.Fatalf("GetValidIDToken metadata fallback failed: %v", err)
	}
	if hitCount.Load() != 1 {
		t.Fatalf("expected 1 metadata server request, got %d", hitCount.Load())
	}
	claims1, err := ParseIDTokenClaims(tok1)
	if err != nil {
		t.Fatalf("ParseIDTokenClaims(tok1): %v", err)
	}
	if claims1.Email != "gke-agent@aparaturafiscala-178410.iam.gserviceaccount.com" {
		t.Fatalf("unexpected metadata email claim: %q", claims1.Email)
	}
	if claims1.Audience != expectedAud {
		t.Fatalf("expected JYNKO_IAP_AUDIENCE %q to win priority, got %q", expectedAud, claims1.Audience)
	}

	// Verify auth.json was NOT written to disk in metadata mode
	credPath, _ := CredentialsPath()
	if _, statErr := os.Stat(credPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected metadata mode not to create %s, got statErr=%v", credPath, statErr)
	}

	// 2. In-memory cache: repeated GetValidIDToken returns cached token without hitting server again
	tok2, err := GetValidIDToken(ctx)
	if err != nil {
		t.Fatalf("second GetValidIDToken failed: %v", err)
	}
	if tok2 != tok1 || hitCount.Load() != 1 {
		t.Fatalf("expected cached token on second GetValidIDToken (hits=1), got hits=%d same=%v", hitCount.Load(), tok2 == tok1)
	}

	// 3. ForceRefreshIDToken bypasses in-memory cache and hits metadata server again
	tok3, err := ForceRefreshIDToken(ctx)
	if err != nil {
		t.Fatalf("ForceRefreshIDToken failed: %v", err)
	}
	if hitCount.Load() != 2 || tok3 == tok1 {
		t.Fatalf("expected ForceRefreshIDToken to fetch a fresh token (hits=2), got hits=%d same=%v", hitCount.Load(), tok3 == tok1)
	}

	// 4. Cache is keyed by audience: switching audience fetches a new token for the new audience
	t.Setenv("JYNKO_IAP_AUDIENCE", "")
	tokClientAud, err := GetValidIDToken(ctx)
	if err != nil {
		t.Fatalf("GetValidIDToken with JYNKO_CLIENT_ID audience failed: %v", err)
	}
	if hitCount.Load() != 3 {
		t.Fatalf("expected new audience to miss cache (hits=3), got %d", hitCount.Load())
	}
	claimsClientAud, _ := ParseIDTokenClaims(tokClientAud)
	if claimsClientAud.Audience != "fallback-client-id.apps.googleusercontent.com" {
		t.Fatalf("expected JYNKO_CLIENT_ID audience, got %q", claimsClientAud.Audience)
	}

	// 5. When auth.json DOES exist:
	//    - Default mode preserves auth.json token without calling metadata server.
	//    - JYNKO_AUTH_MODE=metadata overrides auth.json and fetches from metadata server (also testing http:// prefix on GCE_METADATA_HOST).
	localJWT := makeTestJWT(map[string]interface{}{
		"email":          "workstation-user@company.com",
		"email_verified": true,
		"aud":            "desktop-client.apps.googleusercontent.com",
		"exp":            time.Now().Add(45 * time.Minute).Unix(),
	})
	if err := SaveCredentials(&Credentials{
		ClientID:     "desktop-client.apps.googleusercontent.com",
		RefreshToken: "local-refresh-token",
		IDToken:      localJWT,
		ExpiresAt:    time.Now().Add(45 * time.Minute),
		Email:        "workstation-user@company.com",
	}); err != nil {
		t.Fatalf("SaveCredentials: %v", err)
	}

	gotLocal, err := GetValidIDToken(ctx)
	if err != nil || gotLocal != localJWT || hitCount.Load() != 3 {
		t.Fatalf("expected existing auth.json to be used when JYNKO_AUTH_MODE is unset (hits=3), got err=%v hits=%d", err, hitCount.Load())
	}

	ResetMetadataTokenCache()
	t.Setenv("JYNKO_AUTH_MODE", "metadata")
	t.Setenv("GCE_METADATA_HOST", metaSrv.URL) // includes http:// prefix
	gotForcedMeta, err := GetValidIDToken(ctx)
	if err != nil {
		t.Fatalf("GetValidIDToken with JYNKO_AUTH_MODE=metadata failed: %v", err)
	}
	if gotForcedMeta == localJWT || hitCount.Load() != 4 {
		t.Fatalf("expected JYNKO_AUTH_MODE=metadata to override auth.json (hits=4), got hits=%d", hitCount.Load())
	}

	// 6. Graceful error mentioning 'jynko login' when neither auth.json nor metadata server is reachable
	offlineHome := t.TempDir()
	t.Setenv("HOME", offlineHome)
	t.Setenv("JYNKO_AUTH_MODE", "")
	ResetMetadataTokenCache()
	metaSrv.Close() // make metadata endpoint unreachable

	_, err = GetValidIDToken(ctx)
	if err == nil {
		t.Fatalf("expected error when auth.json is absent and metadata server is closed, got nil")
	}
	if !strings.Contains(err.Error(), "jynko login") {
		t.Fatalf("expected error to mention 'jynko login', got %q", err.Error())
	}
}
