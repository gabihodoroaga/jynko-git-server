package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"google.golang.org/api/idtoken"
)

const (
	// IAPIssuer is the required `iss` claim for Google Cloud IAP signed assertions (`X-Goog-IAP-JWT-Assertion`).
	IAPIssuer = "https://cloud.google.com/iap"

	googleOIDCIssuerHTTPS = "https://accounts.google.com"
	googleOIDCIssuerBare  = "accounts.google.com"
)

// ErrUnauthenticated is returned when a request lacks a valid Google Cloud IAP or OIDC assertion.
var ErrUnauthenticated = errors.New("unauthenticated request: missing or invalid identity assertion")

type contextKey string

const (
	userEmailContextKey  contextKey = "authenticatedUserEmail"
	authMethodContextKey contextKey = "authenticatedMethod"
)

// AuthMethod identifies which mechanism authenticated an incoming HTTP request.
type AuthMethod string

const (
	AuthMethodIAP  AuthMethod = "iap"
	AuthMethodOIDC AuthMethod = "oidc"
	AuthMethodDev  AuthMethod = "dev"
)

// Identity holds the verified user email and authentication mechanism for a request.
type Identity struct {
	Email  string
	Method AuthMethod
}

// WithUser returns a new context carrying the authenticated user's email address.
func WithUser(ctx context.Context, email string) context.Context {
	return context.WithValue(ctx, userEmailContextKey, strings.ToLower(strings.TrimSpace(email)))
}

// WithIdentity returns a new context carrying both the authenticated user's email and AuthMethod.
func WithIdentity(ctx context.Context, id Identity) context.Context {
	ctx = WithUser(ctx, id.Email)
	if id.Method != "" {
		ctx = context.WithValue(ctx, authMethodContextKey, id.Method)
	}
	return ctx
}

// UserFromContext extracts the authenticated user's email from ctx, or returns "" if unauthenticated.
func UserFromContext(ctx context.Context) string {
	val, _ := ctx.Value(userEmailContextKey).(string)
	return val
}

// MethodFromContext extracts the authentication method from ctx, or returns "" if unset.
func MethodFromContext(ctx context.Context) AuthMethod {
	val, _ := ctx.Value(authMethodContextKey).(AuthMethod)
	return val
}

// TokenValidator validates a signed JWT assertion for a single expected audience and returns the verified email.
type TokenValidator func(ctx context.Context, token, audience string) (string, error)

// PayloadValidator cryptographically validates a JWT signature, expiry, and audience and returns its parsed payload.
type PayloadValidator func(ctx context.Context, token, audience string) (*idtoken.Payload, error)

// DefaultIAPTokenValidator validates Google Cloud IAP JWTs (`X-Goog-IAP-JWT-Assertion`) using `google.golang.org/api/idtoken`,
// requiring a non-empty `audience` and `iss == "https://cloud.google.com/iap"`.
func DefaultIAPTokenValidator(ctx context.Context, token, audience string) (string, error) {
	return validateIAPWithPayloadValidator(ctx, idtoken.Validate, token, audience)
}

// DefaultOIDCTokenValidator validates Google OIDC ID tokens (`Authorization: Bearer <id_token>`) using `google.golang.org/api/idtoken`,
// requiring a non-empty `audience`, `iss` in `{"https://accounts.google.com", "accounts.google.com"}`, and `email_verified == true`.
func DefaultOIDCTokenValidator(ctx context.Context, token, audience string) (string, error) {
	return validateOIDCWithPayloadValidator(ctx, idtoken.Validate, token, audience)
}

func validateIAPWithPayloadValidator(ctx context.Context, pv PayloadValidator, token, audience string) (string, error) {
	aud := strings.TrimSpace(audience)
	if aud == "" {
		return "", errors.New("iap audience is required")
	}
	payload, err := pv(ctx, token, aud)
	if err != nil {
		return "", fmt.Errorf("validate iap jwt: %w", err)
	}
	if payload == nil {
		return "", errors.New("iap jwt payload is nil")
	}
	if payload.Audience != aud {
		return "", fmt.Errorf("iap jwt audience %q does not match %q", payload.Audience, aud)
	}
	if payload.Issuer != IAPIssuer {
		return "", fmt.Errorf("unexpected iap jwt issuer %q", payload.Issuer)
	}
	return extractEmailClaim(payload.Claims, "iap jwt")
}

func validateOIDCWithPayloadValidator(ctx context.Context, pv PayloadValidator, token, audience string) (string, error) {
	aud := strings.TrimSpace(audience)
	if aud == "" {
		return "", errors.New("oidc audience is required")
	}
	payload, err := pv(ctx, token, aud)
	if err != nil {
		return "", fmt.Errorf("validate oidc jwt: %w", err)
	}
	if payload == nil {
		return "", errors.New("oidc jwt payload is nil")
	}
	if payload.Audience != aud {
		return "", fmt.Errorf("oidc jwt audience %q does not match %q", payload.Audience, aud)
	}
	if payload.Issuer != googleOIDCIssuerHTTPS && payload.Issuer != googleOIDCIssuerBare {
		return "", fmt.Errorf("unexpected oidc jwt issuer %q", payload.Issuer)
	}
	verified, ok := payload.Claims["email_verified"].(bool)
	if !ok || !verified {
		return "", errors.New("oidc jwt email_verified claim must be true")
	}
	return extractEmailClaim(payload.Claims, "oidc jwt")
}

func extractEmailClaim(claims map[string]any, tokenKind string) (string, error) {
	email, _ := claims["email"].(string)
	email = strings.ToLower(strings.TrimSpace(email))
	if email == "" || !strings.Contains(email, "@") {
		return "", fmt.Errorf("%s payload missing valid email claim", tokenKind)
	}
	return email, nil
}

// AuthenticatorConfig configures separate audience and claim validation for Google Cloud IAP assertions
// (`X-Goog-IAP-JWT-Assertion`) and Google OIDC Bearer tokens (`Authorization: Bearer`).
type AuthenticatorConfig struct {
	IAPAudience          string
	AllowedOIDCAudiences []string
	AllowDevAuth         bool
	DevUserEmail         string
	PayloadValidator     PayloadValidator
	IAPValidator         TokenValidator
	OIDCValidator        TokenValidator
}

// Authenticator verifies Google Cloud IAP and OIDC identity assertions on incoming HTTP requests.
type Authenticator struct {
	iapAudience   string
	oidcAudiences []string
	allowDevAuth  bool
	devUserEmail  string
	iapValidator  TokenValidator
	oidcValidator TokenValidator
}

// NewAuthenticatorWithConfig creates an Authenticator with distinct IAP and OIDC audience/issuer policies.
func NewAuthenticatorWithConfig(cfg AuthenticatorConfig) *Authenticator {
	pv := cfg.PayloadValidator
	if pv == nil {
		pv = idtoken.Validate
	}

	iapVal := cfg.IAPValidator
	if iapVal == nil {
		iapVal = func(ctx context.Context, token, audience string) (string, error) {
			return validateIAPWithPayloadValidator(ctx, pv, token, audience)
		}
	}

	oidcVal := cfg.OIDCValidator
	if oidcVal == nil {
		oidcVal = func(ctx context.Context, token, audience string) (string, error) {
			return validateOIDCWithPayloadValidator(ctx, pv, token, audience)
		}
	}

	var cleanedOIDC []string
	seen := make(map[string]bool)
	for _, aud := range cfg.AllowedOIDCAudiences {
		trimmed := strings.TrimSpace(aud)
		if trimmed != "" && !seen[trimmed] {
			seen[trimmed] = true
			cleanedOIDC = append(cleanedOIDC, trimmed)
		}
	}

	return &Authenticator{
		iapAudience:   strings.TrimSpace(cfg.IAPAudience),
		oidcAudiences: cleanedOIDC,
		allowDevAuth:  cfg.AllowDevAuth,
		devUserEmail:  strings.ToLower(strings.TrimSpace(cfg.DevUserEmail)),
		iapValidator:  iapVal,
		oidcValidator: oidcVal,
	}
}

// NewAuthenticator creates an Authenticator. When a custom `validator` is injected (e.g. in unit tests),
// it is used for both IAP and Bearer validation against `iapAudience`; when `validator` is nil,
// strict IAP validation is used for `X-Goog-IAP-JWT-Assertion` only.
func NewAuthenticator(iapAudience string, allowDevAuth bool, devUserEmail string, validator TokenValidator) *Authenticator {
	cfg := AuthenticatorConfig{
		IAPAudience:  iapAudience,
		AllowDevAuth: allowDevAuth,
		DevUserEmail: devUserEmail,
	}
	if validator != nil {
		cfg.IAPValidator = validator
		cfg.OIDCValidator = validator
		if strings.TrimSpace(iapAudience) != "" {
			cfg.AllowedOIDCAudiences = []string{iapAudience}
		}
	}
	return NewAuthenticatorWithConfig(cfg)
}

func (a *Authenticator) validateOIDCToken(ctx context.Context, token string) (string, error) {
	if len(a.oidcAudiences) == 0 {
		return "", errors.New("ALLOWED_OIDC_AUDIENCES is not configured")
	}
	var lastErr error
	for _, aud := range a.oidcAudiences {
		email, err := a.oidcValidator(ctx, token, aud)
		if err == nil && email != "" {
			return strings.ToLower(strings.TrimSpace(email)), nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("oidc token validation failed")
	}
	return "", lastErr
}

// AllowDevAuth reports whether local development authentication (`ALLOW_DEV_AUTH=true`) is enabled.
func (a *Authenticator) AllowDevAuth() bool {
	if a == nil {
		return false
	}
	return a.allowDevAuth
}

// DefaultDevUserEmail returns the configured default development user email (`DEV_USER_EMAIL`) when `allowDevAuth` is enabled.
func (a *Authenticator) DefaultDevUserEmail() string {
	if a == nil || !a.allowDevAuth {
		return ""
	}
	return a.devUserEmail
}

func isValidDevEmail(raw string) (string, bool) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if len(email) < 3 || len(email) > 254 {
		return "", false
	}
	for _, r := range email {
		if r <= 0x20 || r == 0x7f {
			return "", false
		}
	}
	at := strings.IndexByte(email, '@')
	if at <= 0 || at != strings.LastIndexByte(email, '@') || at == len(email)-1 {
		return "", false
	}
	domain := email[at+1:]
	if strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return "", false
	}
	return email, true
}

// AuthenticateRequest verifies the caller's identity from `X-Goog-IAP-JWT-Assertion`,
// `Authorization: Bearer <OIDC_JWT>`, or development fallback headers when `allowDevAuth` is enabled.
// Unverified headers (such as bare `X-Goog-Authenticated-User-Email`) are never trusted.
func (a *Authenticator) AuthenticateRequest(r *http.Request) (string, error) {
	id, err := a.AuthenticateRequestDetailed(r)
	if err != nil {
		return "", err
	}
	return id.Email, nil
}

// AuthenticateRequestDetailed verifies the caller's identity and returns both the normalized email
// and the authentication mechanism (`iap`, `oidc`, or `dev`).
func (a *Authenticator) AuthenticateRequestDetailed(r *http.Request) (Identity, error) {
	// 1. Primary path: Google Cloud IAP signed JWT header (`X-Goog-IAP-JWT-Assertion`).
	// Fails closed whenever the header is present so invalid assertions can never fall through.
	if assertion := strings.TrimSpace(r.Header.Get("X-Goog-IAP-JWT-Assertion")); assertion != "" {
		if a.iapAudience == "" {
			return Identity{}, fmt.Errorf("%w: IAP_AUDIENCE is not configured", ErrUnauthenticated)
		}
		email, err := a.iapValidator(r.Context(), assertion, a.iapAudience)
		if err != nil || email == "" {
			return Identity{}, fmt.Errorf("%w: %v", ErrUnauthenticated, err)
		}
		return Identity{
			Email:  strings.ToLower(strings.TrimSpace(email)),
			Method: AuthMethodIAP,
		}, nil
	}

	// 2. OIDC Bearer JWT (e.g. direct Git CLI / MCP client when not traversing IAP).
	if authHeader := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(strings.ToLower(authHeader), "bearer ") {
		token := strings.TrimSpace(authHeader[7:])
		if strings.Count(token, ".") == 2 {
			email, err := a.validateOIDCToken(r.Context(), token)
			if err != nil {
				return Identity{}, fmt.Errorf("%w: %v", ErrUnauthenticated, err)
			}
			return Identity{Email: email, Method: AuthMethodOIDC}, nil
		}
		if a.allowDevAuth {
			if devEmail, ok := isValidDevEmail(token); ok {
				return Identity{Email: devEmail, Method: AuthMethodDev}, nil
			}
		}
		return Identity{}, ErrUnauthenticated
	}

	// 3. Basic Auth credential helper carrying an OIDC JWT as password (e.g. username=oauth2, password=<token>).
	if _, pass, ok := r.BasicAuth(); ok && strings.Count(pass, ".") == 2 {
		email, err := a.validateOIDCToken(r.Context(), pass)
		if err == nil && email != "" {
			return Identity{Email: email, Method: AuthMethodOIDC}, nil
		}
		if !a.allowDevAuth {
			return Identity{}, fmt.Errorf("%w: %v", ErrUnauthenticated, err)
		}
	}

	// 4. Development / local test mode fallback (never enabled in production unless ALLOW_DEV_AUTH=true).
	if a.allowDevAuth {
		if rawDevValues, present := r.Header["X-Dev-User-Email"]; present && len(rawDevValues) > 0 {
			rawDevHeader := strings.TrimSpace(r.Header.Get("X-Dev-User-Email"))
			if rawDevHeader != "" {
				devEmail, ok := isValidDevEmail(rawDevHeader)
				if !ok {
					return Identity{}, fmt.Errorf("%w: invalid X-Dev-User-Email header", ErrUnauthenticated)
				}
				return Identity{Email: devEmail, Method: AuthMethodDev}, nil
			}
		}
		if user, _, ok := r.BasicAuth(); ok && strings.TrimSpace(user) != "" {
			return Identity{
				Email:  strings.ToLower(strings.TrimSpace(user)),
				Method: AuthMethodDev,
			}, nil
		}
		if a.devUserEmail != "" {
			return Identity{Email: a.devUserEmail, Method: AuthMethodDev}, nil
		}
	}

	return Identity{}, ErrUnauthenticated
}

// Middleware enforces authentication on an http.Handler and attaches the verified identity to the request context.
func (a *Authenticator) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := a.AuthenticateRequestDetailed(r)
		if err != nil {
			w.Header().Set("WWW-Authenticate", `Bearer realm="Google Cloud IAP"`)
			http.Error(w, err.Error(), http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r.WithContext(WithIdentity(r.Context(), id)))
	})
}
