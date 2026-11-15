package desktopauth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// DefaultPort is the preferred local loopback port for the OAuth callback.
const DefaultPort = 8085

// GoogleRevokeEndpoint is Google's OAuth 2.0 token revocation endpoint.
const GoogleRevokeEndpoint = "https://oauth2.googleapis.com/revoke"

// DefaultClientID and DefaultClientSecret are injected at build time via -ldflags:
//   -X github.com/gabihodoroaga/jynko-git-server/internal/desktopauth.DefaultClientID=...
//   -X github.com/gabihodoroaga/jynko-git-server/internal/desktopauth.DefaultClientSecret=...
var (
	DefaultClientID     = ""
	DefaultClientSecret = ""
)

// IDTokenClaims represents the claims decoded from a Google OIDC ID token.
type IDTokenClaims struct {
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Audience      string `json:"aud"`
	Subject       string `json:"sub"`
	ExpiresAt     int64  `json:"exp"`
	IssuedAt      int64  `json:"iat"`
}

// ParseIDTokenClaims extracts claims from a raw JWT string without cryptographic verification.
// Cryptographic verification is performed by Google Cloud IAP at the network edge.
func ParseIDTokenClaims(rawJWT string) (*IDTokenClaims, error) {
	parts := strings.Split(rawJWT, ".")
	if len(parts) != 3 {
		return nil, errors.New("malformed JWT: expected 3 dot-separated segments")
	}

	segment := parts[1]
	// Pad base64 string if necessary
	if rem := len(segment) % 4; rem != 0 {
		segment += strings.Repeat("=", 4-rem)
	}

	payload, err := base64.URLEncoding.DecodeString(segment)
	if err != nil {
		// Fallback to RawURLEncoding
		payload, err = base64.RawURLEncoding.DecodeString(parts[1])
		if err != nil {
			return nil, fmt.Errorf("decode JWT payload: %w", err)
		}
	}

	var claims IDTokenClaims
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, fmt.Errorf("parse JWT payload JSON: %w", err)
	}

	if claims.Email == "" {
		return nil, errors.New("JWT payload missing 'email' claim")
	}

	return &claims, nil
}

// LoginOptions configures the OAuth 2.0 loopback login flow.
type LoginOptions struct {
	ClientID     string
	ClientSecret string
	Port         int
	LoginHint    string
}

// BuildAuthCodeURL constructs the Google OAuth 2.0 authorization URL with PKCE S256,
// offline refresh token access, account chooser (`prompt=select_account consent`), and optional `login_hint`.
func BuildAuthCodeURL(conf *oauth2.Config, state, pkceVerifier, loginHint string) string {
	opts := []oauth2.AuthCodeOption{
		oauth2.AccessTypeOffline,
		oauth2.SetAuthURLParam("prompt", "select_account consent"),
		oauth2.S256ChallengeOption(pkceVerifier),
	}
	if hint := strings.TrimSpace(loginHint); hint != "" {
		opts = append(opts, oauth2.SetAuthURLParam("login_hint", hint))
	}
	return conf.AuthCodeURL(state, opts...)
}

// Login initiates the browser-based OAuth 2.0 code exchange flow.
func Login(ctx context.Context, opts LoginOptions) (*Credentials, error) {
	if opts.ClientID == "" {
		opts.ClientID = DefaultClientID
	}
	if opts.ClientSecret == "" {
		opts.ClientSecret = DefaultClientSecret
	}
	if opts.ClientID == "" {
		return nil, errors.New("OAuth client ID is not configured: pass --client-id, set DESKTOP_CLIENT_ID, or inject DefaultClientID at build time via -ldflags")
	}

	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
	}

	port := opts.Port
	if port == 0 {
		port = DefaultPort
	}

	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		// Fallback to dynamic ephemeral port if preferred port is already bound
		listener, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, fmt.Errorf("start local OAuth listener: %w", err)
		}
	}
	defer listener.Close()

	assignedPort := listener.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/callback", assignedPort)

	conf := &oauth2.Config{
		ClientID:     opts.ClientID,
		ClientSecret: opts.ClientSecret,
		Endpoint:     google.Endpoint,
		RedirectURL:  redirectURI,
		Scopes: []string{
			"openid",
			"https://www.googleapis.com/auth/userinfo.email",
			"https://www.googleapis.com/auth/userinfo.profile",
		},
	}

	// Generate cryptographically random state parameter and PKCE S256 code verifier
	stateBytes := make([]byte, 16)
	if _, err := rand.Read(stateBytes); err != nil {
		return nil, fmt.Errorf("generate random state: %w", err)
	}
	state := base64.RawURLEncoding.EncodeToString(stateBytes)
	pkceVerifier := oauth2.GenerateVerifier()

	// Build authorization URL requesting offline access and explicit account chooser
	authURL := BuildAuthCodeURL(conf, state, pkceVerifier, opts.LoginHint)

	codeChan := make(chan string, 1)
	errChan := make(chan error, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if errParam := query.Get("error"); errParam != "" {
			errDesc := query.Get("error_description")
			msg := fmt.Sprintf("Authentication failed: %s (%s)", errParam, errDesc)
			http.Error(w, msg, http.StatusBadRequest)
			errChan <- errors.New(msg)
			return
		}

		if query.Get("state") != state {
			msg := "Invalid state parameter: possible CSRF attempt"
			http.Error(w, msg, http.StatusBadRequest)
			errChan <- errors.New(msg)
			return
		}

		code := query.Get("code")
		if code == "" {
			msg := "Missing authorization code"
			http.Error(w, msg, http.StatusBadRequest)
			errChan <- errors.New(msg)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`<!DOCTYPE html>
<html>
<head>
  <meta charset="utf-8">
  <title>jynko Authentication Successful</title>
  <style>
    body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Helvetica, Arial, sans-serif; display: flex; align-items: center; justify-content: center; height: 100vh; margin: 0; background-color: #f8fafc; color: #0f172a; }
    .card { background: white; padding: 2.5rem; border-radius: 12px; box-shadow: 0 4px 6px -1px rgb(0 0 0 / 0.1), 0 2px 4px -2px rgb(0 0 0 / 0.1); text-align: center; max-width: 440px; }
    .icon { width: 56px; height: 56px; margin: 0 auto 1.5rem; border-radius: 50%; background: #dcfce7; display: flex; align-items: center; justify-content: center; }
    .icon svg { width: 28px; height: 28px; color: #16a34a; }
    h1 { font-size: 1.5rem; margin: 0 0 0.5rem; font-weight: 600; }
    p { color: #64748b; font-size: 0.95rem; line-height: 1.5; margin: 0; }
  </style>
</head>
<body>
  <div class="card">
    <div class="icon">
      <svg fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M5 13l4 4L19 7"></path></svg>
    </div>
    <h1>Authentication Successful!</h1>
    <p>You can safely close this browser window and return to your terminal.</p>
  </div>
</body>
</html>`))

		codeChan <- code
	})

	server := &http.Server{
		Handler:      mux,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
	}

	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errChan <- err
		}
	}()

	fmt.Printf("Opening your browser to authenticate with Google...\n")
	fmt.Printf("If it does not open automatically, visit this URL:\n%s\n\n", authURL)

	if err := OpenBrowser(authURL); err != nil {
		fmt.Printf("Could not launch browser automatically: %v\n", err)
	}

	select {
	case code := <-codeChan:
		// Shut down local server gracefully
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)

		// Exchange code for tokens using PKCE code verifier
		token, err := conf.Exchange(ctx, code, oauth2.VerifierOption(pkceVerifier))
		if err != nil {
			return nil, fmt.Errorf("exchange auth code: %w", err)
		}

		rawIDToken, _ := token.Extra("id_token").(string)
		if rawIDToken == "" {
			return nil, errors.New("google token endpoint did not return an id_token")
		}

		claims, err := ParseIDTokenClaims(rawIDToken)
		if err != nil {
			return nil, fmt.Errorf("parse id_token claims: %w", err)
		}

		// Do not persist build-time DefaultClientSecret in plaintext on disk;
		// GetValidIDToken automatically falls back to DefaultClientSecret at runtime.
		persistedSecret := opts.ClientSecret
		if persistedSecret == DefaultClientSecret {
			persistedSecret = ""
		}

		creds := &Credentials{
			ClientID:     opts.ClientID,
			ClientSecret: persistedSecret,
			RefreshToken: token.RefreshToken,
			IDToken:      rawIDToken,
			AccessToken:  token.AccessToken,
			ExpiresAt:    time.Unix(claims.ExpiresAt, 0),
			Email:        claims.Email,
		}

		if err := SaveCredentials(creds); err != nil {
			return nil, fmt.Errorf("save credentials: %w", err)
		}

		return creds, nil

	case err := <-errChan:
		_ = server.Close()
		return nil, err

	case <-ctx.Done():
		_ = server.Close()
		return nil, ctx.Err()
	}
}

// RevokeToken revokes an OAuth refresh or access token against the specified OAuth2 revocation endpoint.
func RevokeToken(ctx context.Context, revokeEndpoint, token string, client *http.Client) error {
	tok := strings.TrimSpace(token)
	if tok == "" {
		return nil
	}
	endpoint := strings.TrimSpace(revokeEndpoint)
	if endpoint == "" {
		endpoint = GoogleRevokeEndpoint
	}
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}

	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	form := url.Values{"token": {tok}}.Encode()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, strings.NewReader(form))
	if err != nil {
		return fmt.Errorf("create revoke request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("revoke oauth token: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("revoke oauth token returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// RevokeAndDeleteCredentials best-effort revokes the locally stored refresh/access token at
// `revokeEndpoint` (defaulting to GoogleRevokeEndpoint) and unconditionally deletes `~/.config/jynko/auth.json`.
func RevokeAndDeleteCredentials(ctx context.Context, revokeEndpoint string, client *http.Client) (bool, error) {
	revoked := false
	if creds, err := LoadCredentials(); err == nil && creds != nil {
		tok := strings.TrimSpace(creds.RefreshToken)
		if tok == "" {
			tok = strings.TrimSpace(creds.AccessToken)
		}
		if tok != "" {
			if revErr := RevokeToken(ctx, revokeEndpoint, tok, client); revErr == nil {
				revoked = true
			}
		}
	}
	if err := DeleteCredentials(); err != nil {
		return revoked, err
	}
	return revoked, nil
}

// OpenBrowser launches the user's default web browser for the given URL.
func OpenBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "linux":
		cmd = exec.Command("xdg-open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		return fmt.Errorf("unsupported operating system: %s", runtime.GOOS)
	}
	return cmd.Start()
}
