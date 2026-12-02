package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gabihodoroaga/jynko-git-server/internal/store"
	"google.golang.org/api/idtoken"
)

func TestIAPAuthenticatorAndRBAC(t *testing.T) {
	ctx := context.Background()
	meta := store.NewMemoryStore()

	mockValidator := func(_ context.Context, token, audience string) (string, error) {
		if audience != "expected-aud" {
			return "", errors.New("invalid audience")
		}
		switch token {
		case "valid.iap.alice":
			return "alice@company.com", nil
		case "valid.iap.bob":
			return "bob@company.com", nil
		case "valid.iap.charlie":
			return "charlie@company.com", nil
		default:
			return "", errors.New("invalid signature")
		}
	}

	authn := NewAuthenticator("expected-aud", false, "", mockValidator)

	// 1. Verify X-Goog-IAP-JWT-Assertion succeeds
	req := httptest.NewRequest(http.MethodGet, "/repos", nil)
	req.Header.Set("X-Goog-IAP-JWT-Assertion", "valid.iap.alice")
	email, err := authn.AuthenticateRequest(req)
	if err != nil || email != "alice@company.com" {
		t.Fatalf("expected alice@company.com, got %q (err=%v)", email, err)
	}

	// 2. Verify Authorization: Bearer <OIDC_JWT> (Git CLI / MCP client) succeeds
	reqBearer := httptest.NewRequest(http.MethodGet, "/git/alice/repo.git/info/refs", nil)
	reqBearer.Header.Set("Authorization", "Bearer valid.iap.bob")
	email, err = authn.AuthenticateRequest(reqBearer)
	if err != nil || email != "bob@company.com" {
		t.Fatalf("expected bob@company.com, got %q (err=%v)", email, err)
	}

	// 3. Verify missing/invalid token fails when allowDevAuth == false
	reqUnauth := httptest.NewRequest(http.MethodGet, "/repos", nil)
	if _, err := authn.AuthenticateRequest(reqUnauth); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expected ErrUnauthenticated, got %v", err)
	}

	// 4. Test RBAC roles and visibility (private vs internal)
	privRepo := &store.Repository{
		Owner:      "alice",
		OwnerEmail: "alice@company.com",
		Name:       "secret-api",
		Visibility: store.VisibilityPrivate,
	}
	if err := meta.CreateRepository(ctx, privRepo); err != nil {
		t.Fatalf("CreateRepository failed: %v", err)
	}
	if err := meta.SetCollaborator(ctx, privRepo.ID, &store.Collaborator{
		Email: "bob@company.com",
		Role:  store.RoleRead,
	}); err != nil {
		t.Fatalf("SetCollaborator failed: %v", err)
	}

	// Alice is owner -> admin
	if _, role, err := CheckRepoAccess(ctx, meta, privRepo.ID, "alice@company.com", store.RoleAdmin); err != nil || role != store.RoleAdmin {
		t.Fatalf("expected alice to have admin access, got role=%s err=%v", role, err)
	}

	// Bob has read -> allowed for read, forbidden for write
	if _, _, err := CheckRepoAccess(ctx, meta, privRepo.ID, "bob@company.com", store.RoleRead); err != nil {
		t.Fatalf("expected bob read access to succeed, got %v", err)
	}
	if _, _, err := CheckRepoAccess(ctx, meta, privRepo.ID, "bob@company.com", store.RoleWrite); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected bob write access to fail with ErrForbidden, got %v", err)
	}

	// Charlie is not a collaborator on private repo -> forbidden even for read
	if _, _, err := CheckRepoAccess(ctx, meta, privRepo.ID, "charlie@company.com", store.RoleRead); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected charlie read on private repo to fail, got %v", err)
	}

	// Switch repo visibility to internal -> Charlie now automatically gets read access (but not write)
	privRepo.Visibility = store.VisibilityInternal
	_ = meta.UpdateRepository(ctx, privRepo)

	if _, role, err := CheckRepoAccess(ctx, meta, privRepo.ID, "charlie@company.com", store.RoleRead); err != nil || role != store.RoleRead {
		t.Fatalf("expected charlie read on internal repo to succeed, got role=%s err=%v", role, err)
	}
	if _, _, err := CheckRepoAccess(ctx, meta, privRepo.ID, "charlie@company.com", store.RoleWrite); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected charlie write on internal repo to fail, got %v", err)
	}
}

func TestStrictIAPAndOIDCSeparationAndHeaderHardening(t *testing.T) {
	const (
		iapAud     = "/projects/123456789012/locations/europe-west3/services/jynko-git-server-prd"
		desktopAud = "123456789012-desktop.apps.googleusercontent.com"
		otherAud   = "99999999999-unrelated.apps.googleusercontent.com"
	)

	fakePayloads := map[string]*idtoken.Payload{
		"iap.valid.alice": {
			Issuer:   IAPIssuer,
			Audience: iapAud,
			Claims: map[string]any{
				"email": "Alice@Company.com",
			},
		},
		"oidc.valid.bob": {
			Issuer:   "https://accounts.google.com",
			Audience: desktopAud,
			Claims: map[string]any{
				"email":          "Bob@Company.com",
				"email_verified": true,
			},
		},
		"oidc.unverified.eve": {
			Issuer:   "https://accounts.google.com",
			Audience: desktopAud,
			Claims: map[string]any{
				"email":          "eve@company.com",
				"email_verified": false,
			},
		},
		"oidc.otherapp.mallory": {
			Issuer:   "https://accounts.google.com",
			Audience: otherAud,
			Claims: map[string]any{
				"email":          "mallory@company.com",
				"email_verified": true,
			},
		},
	}

	pv := func(_ context.Context, token, expectedAud string) (*idtoken.Payload, error) {
		p, ok := fakePayloads[token]
		if !ok {
			return nil, errors.New("invalid signature")
		}
		if expectedAud != "" && p.Audience != expectedAud {
			return nil, errors.New("audience mismatch")
		}
		return p, nil
	}

	authn := NewAuthenticatorWithConfig(AuthenticatorConfig{
		IAPAudience:          iapAud,
		AllowedOIDCAudiences: []string{desktopAud},
		AllowDevAuth:         false,
		PayloadValidator:     pv,
	})

	// 1. Valid IAP assertion + forwarded Desktop OIDC Bearer token (real Cloud Run IAP CLI flow) -> succeeds with no Catch-22!
	reqBoth := httptest.NewRequest(http.MethodGet, "/git/alice/repo.git/info/refs", nil)
	reqBoth.Header.Set("X-Goog-IAP-JWT-Assertion", "iap.valid.alice")
	reqBoth.Header.Set("Authorization", "Bearer oidc.valid.bob")
	email, err := authn.AuthenticateRequest(reqBoth)
	if err != nil || email != "alice@company.com" {
		t.Fatalf("expected IAP assertion alice@company.com, got %q (err=%v)", email, err)
	}

	// 2. Direct OIDC Bearer token (no IAP header) -> succeeds via AllowedOIDCAudiences!
	reqOIDC := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	reqOIDC.Header.Set("Authorization", "Bearer oidc.valid.bob")
	email, err = authn.AuthenticateRequest(reqOIDC)
	if err != nil || email != "bob@company.com" {
		t.Fatalf("expected OIDC bearer bob@company.com, got %q (err=%v)", email, err)
	}

	// 3. Invalid X-Goog-IAP-JWT-Assertion MUST fail closed even if a valid Bearer header or X-Goog-Authenticated-User-Email is present
	reqForgedIAP := httptest.NewRequest(http.MethodGet, "/api/v1/repos", nil)
	reqForgedIAP.Header.Set("X-Goog-IAP-JWT-Assertion", "forged.iap.token")
	reqForgedIAP.Header.Set("Authorization", "Bearer oidc.valid.bob")
	reqForgedIAP.Header.Set("X-Goog-Authenticated-User-Email", "accounts.google.com:admin@company.com")
	if _, err := authn.AuthenticateRequest(reqForgedIAP); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expected forged X-Goog-IAP-JWT-Assertion to fail closed, got %v", err)
	}

	// 4. Bare X-Goog-Authenticated-User-Email MUST NEVER be trusted (even when IAPAudience == "")
	unconfiguredAuthn := NewAuthenticatorWithConfig(AuthenticatorConfig{
		IAPAudience:      "",
		AllowDevAuth:     false,
		PayloadValidator: pv,
	})
	reqSpoofHeader := httptest.NewRequest(http.MethodGet, "/api/v1/repos", nil)
	reqSpoofHeader.Header.Set("X-Goog-Authenticated-User-Email", "accounts.google.com:admin@company.com")
	if _, err := unconfiguredAuthn.AuthenticateRequest(reqSpoofHeader); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expected bare X-Goog-Authenticated-User-Email to be rejected, got %v", err)
	}
	reqEmptyIAPAud := httptest.NewRequest(http.MethodGet, "/api/v1/repos", nil)
	reqEmptyIAPAud.Header.Set("X-Goog-IAP-JWT-Assertion", "iap.valid.alice")
	if _, err := unconfiguredAuthn.AuthenticateRequest(reqEmptyIAPAud); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expected empty IAP_AUDIENCE to reject X-Goog-IAP-JWT-Assertion, got %v", err)
	}

	// 5. Cross-issuer confusion: OIDC token in X-Goog-IAP-JWT-Assertion or IAP token in Bearer MUST fail
	crossAuthn := NewAuthenticatorWithConfig(AuthenticatorConfig{
		IAPAudience:          desktopAud,
		AllowedOIDCAudiences: []string{iapAud},
		AllowDevAuth:         false,
		PayloadValidator:     pv,
	})
	reqOIDCAsIAP := httptest.NewRequest(http.MethodGet, "/api/v1/repos", nil)
	reqOIDCAsIAP.Header.Set("X-Goog-IAP-JWT-Assertion", "oidc.valid.bob")
	if _, err := crossAuthn.AuthenticateRequest(reqOIDCAsIAP); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expected OIDC token replayed in X-Goog-IAP-JWT-Assertion to fail issuer check, got %v", err)
	}
	reqIAPAsBearer := httptest.NewRequest(http.MethodGet, "/api/v1/repos", nil)
	reqIAPAsBearer.Header.Set("Authorization", "Bearer iap.valid.alice")
	if _, err := crossAuthn.AuthenticateRequest(reqIAPAsBearer); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expected IAP token replayed in Authorization Bearer to fail issuer check, got %v", err)
	}

	// 6. Unverified email_verified=false and wrong OAuth client aud MUST fail
	reqUnverified := httptest.NewRequest(http.MethodGet, "/api/v1/repos", nil)
	reqUnverified.Header.Set("Authorization", "Bearer oidc.unverified.eve")
	if _, err := authn.AuthenticateRequest(reqUnverified); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expected email_verified=false to fail, got %v", err)
	}
	reqWrongAud := httptest.NewRequest(http.MethodGet, "/api/v1/repos", nil)
	reqWrongAud.Header.Set("Authorization", "Bearer oidc.otherapp.mallory")
	if _, err := authn.AuthenticateRequest(reqWrongAud); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expected unrelated OAuth client audience to fail, got %v", err)
	}

	// 7. Verify AuthenticateRequestDetailed reports accurate AuthMethod ("iap" vs "oidc")
	idIAP, err := authn.AuthenticateRequestDetailed(reqBoth)
	if err != nil || idIAP.Method != AuthMethodIAP || idIAP.Email != "alice@company.com" {
		t.Fatalf("expected AuthMethodIAP for alice@company.com, got %+v (err=%v)", idIAP, err)
	}
	idOIDC, err := authn.AuthenticateRequestDetailed(reqOIDC)
	if err != nil || idOIDC.Method != AuthMethodOIDC || idOIDC.Email != "bob@company.com" {
		t.Fatalf("expected AuthMethodOIDC for bob@company.com, got %+v (err=%v)", idOIDC, err)
	}

	// 8. Verify X-Dev-User-Email rejected when AllowDevAuth=false, validated & accepted when AllowDevAuth=true
	reqDevBlocked := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	reqDevBlocked.Header.Set("X-Dev-User-Email", "dev-override@company.com")
	if _, err := authn.AuthenticateRequestDetailed(reqDevBlocked); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expected X-Dev-User-Email to fail when AllowDevAuth=false, got %v", err)
	}

	devAuthn := NewAuthenticator("", true, "default-dev@localhost", nil)
	reqDevSwitch := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
	reqDevSwitch.Header.Set("X-Dev-User-Email", "  Reviewer.One@Company.com ")
	idDev, err := devAuthn.AuthenticateRequestDetailed(reqDevSwitch)
	if err != nil || idDev.Email != "reviewer.one@company.com" || idDev.Method != AuthMethodDev {
		t.Fatalf("expected normalized dev override email, got %+v (err=%v)", idDev, err)
	}

	// Malformed X-Dev-User-Email must fail closed rather than silently falling back to default-dev@localhost
	for _, badEmail := range []string{"not-an-email", "@missinglocal.com", "missingdomain@", "has space@company.com", "bad@.com"} {
		reqBad := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
		reqBad.Header.Set("X-Dev-User-Email", badEmail)
		if _, err := devAuthn.AuthenticateRequestDetailed(reqBad); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("expected malformed X-Dev-User-Email %q to fail closed, got %v", badEmail, err)
		}
	}
}
