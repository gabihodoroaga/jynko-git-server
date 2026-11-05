package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gabrielhodoroaga/git-cloud-server/internal/store"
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
