package desktopauth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

const (
	// DefaultMetadataHost is the default GCE/GKE Metadata Server hostname.
	DefaultMetadataHost = "metadata.google.internal"

	metadataIdentityPath = "/computeMetadata/v1/instance/service-accounts/default/identity"
	metadataHTTPTimeout  = 5 * time.Second
	tokenExpirySkew      = 2 * time.Minute
)

type cachedMetadataToken struct {
	idToken   string
	expiresAt time.Time
}

var (
	metadataCacheMu    sync.Mutex
	metadataCache      = make(map[string]cachedMetadataToken)
	metadataHTTPClient = &http.Client{Timeout: metadataHTTPTimeout}
)

// IsMetadataAuthForced reports whether `JYNKO_AUTH_MODE=metadata` is explicitly configured.
func IsMetadataAuthForced() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("JYNKO_AUTH_MODE")), "metadata")
}

// ResolveTargetAudience resolves the OIDC target audience for GCE/GKE Workload Identity tokens
// in priority order: `JYNKO_IAP_AUDIENCE` -> `JYNKO_CLIENT_ID` -> `DESKTOP_CLIENT_ID` -> `DefaultClientID`.
func ResolveTargetAudience() string {
	for _, candidate := range []string{
		os.Getenv("JYNKO_IAP_AUDIENCE"),
		os.Getenv("JYNKO_CLIENT_ID"),
		os.Getenv("DESKTOP_CLIENT_ID"),
		DefaultClientID,
	} {
		if trimmed := strings.TrimSpace(candidate); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// ResolveMetadataBaseURL resolves the base URL for the GCE/GKE Metadata Server from `GCE_METADATA_HOST`
// (defaulting to `http://metadata.google.internal`), supporting an optional `http://` or `https://` prefix.
func ResolveMetadataBaseURL() string {
	host := strings.TrimSpace(os.Getenv("GCE_METADATA_HOST"))
	if host == "" {
		host = DefaultMetadataHost
	}
	host = strings.TrimRight(host, "/")
	if strings.HasPrefix(host, "http://") || strings.HasPrefix(host, "https://") {
		return host
	}
	return "http://" + host
}

// ResetMetadataTokenCache clears the in-memory GCE/GKE metadata OIDC token cache.
func ResetMetadataTokenCache() {
	metadataCacheMu.Lock()
	clear(metadataCache)
	metadataCacheMu.Unlock()
}

// GetValidIDToken returns a valid Google OIDC ID token, silently refreshing it if expired.
func GetValidIDToken(ctx context.Context) (string, error) {
	return getIDToken(ctx, false)
}

// ForceRefreshIDToken forces an immediate silent OIDC token refresh (bypassing cached tokens).
func ForceRefreshIDToken(ctx context.Context) (string, error) {
	return getIDToken(ctx, true)
}

func getIDToken(ctx context.Context, forceRefresh bool) (string, error) {
	if IsMetadataAuthForced() {
		return getMetadataIDToken(ctx, forceRefresh, true)
	}

	creds, err := LoadCredentials()
	if err != nil {
		if errors.Is(err, ErrNotLoggedIn) {
			return getMetadataIDToken(ctx, forceRefresh, false)
		}
		return "", err
	}

	// If token has more than 2 minutes of lifetime remaining (and caller didn't request forceRefresh), return cached token
	if !forceRefresh && time.Now().Add(tokenExpirySkew).Before(creds.ExpiresAt) && creds.IDToken != "" {
		return creds.IDToken, nil
	}

	// Token is expired or missing; perform silent background refresh using refresh token
	if creds.RefreshToken == "" {
		return "", errors.New("refresh token missing: please run 'jynko login' again")
	}

	clientID := creds.ClientID
	if clientID == "" {
		clientID = os.Getenv("JYNKO_CLIENT_ID")
	}
	if clientID == "" {
		clientID = os.Getenv("DESKTOP_CLIENT_ID")
	}
	if clientID == "" {
		clientID = DefaultClientID
	}
	if clientID == "" {
		return "", errors.New("OAuth client ID missing for token refresh: run 'jynko login' or set DESKTOP_CLIENT_ID")
	}

	clientSecret := creds.ClientSecret
	if clientSecret == "" {
		clientSecret = os.Getenv("JYNKO_CLIENT_SECRET")
	}
	if clientSecret == "" {
		clientSecret = os.Getenv("DESKTOP_CLIENT_SECRET")
	}
	if clientSecret == "" {
		clientSecret = DefaultClientSecret
	}

	conf := &oauth2.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		Endpoint:     google.Endpoint,
	}

	tokenSource := conf.TokenSource(ctx, &oauth2.Token{
		RefreshToken: creds.RefreshToken,
	})

	newToken, err := tokenSource.Token()
	if err != nil {
		return "", fmt.Errorf("refresh token failed: %w (try running 'jynko login')", err)
	}

	rawIDToken, _ := newToken.Extra("id_token").(string)
	if rawIDToken == "" {
		// In some rare cases Google refresh responses omit id_token unless requested or token had one.
		// If id_token is omitted on refresh, fallback to existing token if still unexpired, or error.
		if creds.IDToken != "" && time.Now().Before(creds.ExpiresAt) {
			return creds.IDToken, nil
		}
		return "", errors.New("google token endpoint did not include refreshed id_token: please run 'jynko login'")
	}

	claims, err := ParseIDTokenClaims(rawIDToken)
	if err != nil {
		return "", fmt.Errorf("parse refreshed id_token: %w", err)
	}

	creds.IDToken = rawIDToken
	creds.AccessToken = newToken.AccessToken
	creds.ExpiresAt = time.Unix(claims.ExpiresAt, 0)
	if newToken.RefreshToken != "" {
		creds.RefreshToken = newToken.RefreshToken
	}

	if err := SaveCredentials(creds); err != nil {
		return "", fmt.Errorf("save refreshed credentials: %w", err)
	}

	return creds.IDToken, nil
}

func getMetadataIDToken(ctx context.Context, forceRefresh bool, forcedMode bool) (string, error) {
	audience := ResolveTargetAudience()
	if audience == "" {
		if forcedMode {
			return "", errors.New("OIDC audience is not configured for GCE/GKE metadata auth: set JYNKO_IAP_AUDIENCE, JYNKO_CLIENT_ID, or DESKTOP_CLIENT_ID")
		}
		return "", fmt.Errorf("%w (or set JYNKO_IAP_AUDIENCE / JYNKO_CLIENT_ID for GCE/GKE Workload Identity)", ErrNotLoggedIn)
	}

	if !forceRefresh {
		metadataCacheMu.Lock()
		cached, ok := metadataCache[audience]
		metadataCacheMu.Unlock()
		if ok && cached.idToken != "" && time.Now().Add(tokenExpirySkew).Before(cached.expiresAt) {
			return cached.idToken, nil
		}
	}

	rawToken, claims, err := fetchMetadataIdentityToken(ctx, audience)
	if err != nil {
		if forcedMode {
			return "", fmt.Errorf("fetch GCE/GKE metadata OIDC token: %w", err)
		}
		return "", fmt.Errorf("%w (GCE/GKE metadata server unavailable: %v)", ErrNotLoggedIn, err)
	}

	expiresAt := time.Unix(claims.ExpiresAt, 0)
	metadataCacheMu.Lock()
	metadataCache[audience] = cachedMetadataToken{
		idToken:   rawToken,
		expiresAt: expiresAt,
	}
	metadataCacheMu.Unlock()

	return rawToken, nil
}

func fetchMetadataIdentityToken(ctx context.Context, audience string) (string, *IDTokenClaims, error) {
	endpoint := fmt.Sprintf(
		"%s%s?audience=%s&format=full",
		ResolveMetadataBaseURL(),
		metadataIdentityPath,
		url.QueryEscape(audience),
	)

	reqCtx, cancel := context.WithTimeout(ctx, metadataHTTPTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", nil, fmt.Errorf("build metadata request: %w", err)
	}
	req.Header.Set("Metadata-Flavor", "Google")

	client := metadataHTTPClient
	if client == nil {
		client = &http.Client{Timeout: metadataHTTPTimeout}
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return "", nil, fmt.Errorf("read metadata response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		snippet := strings.TrimSpace(string(bodyBytes))
		if len(snippet) > 200 {
			snippet = snippet[:200] + "..."
		}
		if snippet != "" {
			return "", nil, fmt.Errorf("metadata server returned HTTP %d: %s", resp.StatusCode, snippet)
		}
		return "", nil, fmt.Errorf("metadata server returned HTTP %d", resp.StatusCode)
	}

	rawToken := strings.TrimSpace(string(bodyBytes))
	if rawToken == "" {
		return "", nil, errors.New("metadata server returned empty identity token")
	}

	claims, err := ParseIDTokenClaims(rawToken)
	if err != nil {
		return "", nil, fmt.Errorf("parse metadata identity token claims: %w", err)
	}

	return rawToken, claims, nil
}
