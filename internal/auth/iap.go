package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"google.golang.org/api/idtoken"
)

// ErrUnauthenticated is returned when a request lacks a valid Google Cloud IAP assertion.
var ErrUnauthenticated = errors.New("unauthenticated request: missing or invalid IAP JWT assertion")

type contextKey string

const userEmailContextKey contextKey = "authenticatedUserEmail"

// WithUser returns a new context carrying the authenticated user's email address.
func WithUser(ctx context.Context, email string) context.Context {
	return context.WithValue(ctx, userEmailContextKey, strings.ToLower(strings.TrimSpace(email)))
}

// UserFromContext extracts the authenticated user's email from ctx, or returns "" if unauthenticated.
func UserFromContext(ctx context.Context) string {
	val, _ := ctx.Value(userEmailContextKey).(string)
	return val
}

// TokenValidator validates a signed JWT assertion and returns the verified user or service account email.
type TokenValidator func(ctx context.Context, token, audience string) (string, error)

// DefaultIAPTokenValidator validates Google Cloud IAP / OIDC JWTs using `google.golang.org/api/idtoken`.
func DefaultIAPTokenValidator(ctx context.Context, token, audience string) (string, error) {
	payload, err := idtoken.Validate(ctx, token, audience)
	if err != nil {
		return "", fmt.Errorf("validate iap jwt: %w", err)
	}
	email, _ := payload.Claims["email"].(string)
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" {
		return "", errors.New("iap jwt payload missing email claim")
	}
	return email, nil
}

// Authenticator verifies Google Cloud IAP identity assertions on incoming HTTP requests.
type Authenticator struct {
	iapAudience  string
	allowDevAuth bool
	devUserEmail string
	validator    TokenValidator
}

// NewAuthenticator creates a new IAP Authenticator.
func NewAuthenticator(iapAudience string, allowDevAuth bool, devUserEmail string, validator TokenValidator) *Authenticator {
	if validator == nil {
		validator = DefaultIAPTokenValidator
	}
	return &Authenticator{
		iapAudience:  iapAudience,
		allowDevAuth: allowDevAuth,
		devUserEmail: strings.ToLower(strings.TrimSpace(devUserEmail)),
		validator:    validator,
	}
}

// AuthenticateRequest verifies the caller's identity from `X-Goog-IAP-JWT-Assertion`
// (or dev fallback headers when allowDevAuth is enabled).
func (a *Authenticator) AuthenticateRequest(r *http.Request) (string, error) {
	// 1. Primary path: Google Cloud IAP signed JWT header (when IAP_AUDIENCE is configured or JWT is present).
	if assertion := strings.TrimSpace(r.Header.Get("X-Goog-IAP-JWT-Assertion")); assertion != "" {
		email, err := a.validator(r.Context(), assertion, a.iapAudience)
		if err == nil && email != "" {
			return strings.ToLower(strings.TrimSpace(email)), nil
		}
		// If strict IAP_AUDIENCE pinning is configured, fail immediately on invalid JWT.
		if a.iapAudience != "" {
			return "", fmt.Errorf("%w: %v", ErrUnauthenticated, err)
		}
	}

	// 2. Native Direct Cloud Run IAP / App Engine IAP identity header (`X-Goog-Authenticated-User-Email: accounts.google.com:user@example.com`).
	if iapEmailHeader := strings.TrimSpace(r.Header.Get("X-Goog-Authenticated-User-Email")); iapEmailHeader != "" && a.iapAudience == "" {
		clean := iapEmailHeader
		if idx := strings.LastIndexByte(clean, ':'); idx >= 0 {
			clean = clean[idx+1:]
		}
		clean = strings.ToLower(strings.TrimSpace(clean))
		if strings.Contains(clean, "@") {
			return clean, nil
		}
	}

	// 3. OIDC Bearer JWT (e.g. Git CLI credential helper or MCP client).
	if authHeader := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(authHeader), "bearer ") {
		token := strings.TrimSpace(authHeader[7:])
		if strings.Count(token, ".") == 2 {
			email, err := a.validator(r.Context(), token, a.iapAudience)
			if err != nil {
				return "", fmt.Errorf("%w: %v", ErrUnauthenticated, err)
			}
			return strings.ToLower(strings.TrimSpace(email)), nil
		}
		if a.allowDevAuth && strings.Contains(token, "@") {
			return strings.ToLower(token), nil
		}
	}

	// 4. Basic Auth credential helper carrying an OIDC JWT as password (e.g. username=oauth2, password=<token>).
	if _, pass, ok := r.BasicAuth(); ok && strings.Count(pass, ".") == 2 {
		email, err := a.validator(r.Context(), pass, a.iapAudience)
		if err == nil && email != "" {
			return strings.ToLower(strings.TrimSpace(email)), nil
		}
	}

	// 3. Development / local test mode fallback (never enabled in production unless ALLOW_DEV_AUTH=true).
	if a.allowDevAuth {
		if devHeader := strings.TrimSpace(r.Header.Get("X-Dev-User-Email")); devHeader != "" {
			return strings.ToLower(devHeader), nil
		}
		if user, _, ok := r.BasicAuth(); ok && strings.TrimSpace(user) != "" {
			return strings.ToLower(strings.TrimSpace(user)), nil
		}
		if a.devUserEmail != "" {
			return a.devUserEmail, nil
		}
	}

	return "", ErrUnauthenticated
}

// Middleware enforces authentication on an http.Handler and attaches the verified email to the request context.
func (a *Authenticator) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		email, err := a.AuthenticateRequest(r)
		if err != nil {
			w.Header().Set("WWW-Authenticate", `Bearer realm="Google Cloud IAP"`)
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r.WithContext(WithUser(r.Context(), email)))
	})
}
