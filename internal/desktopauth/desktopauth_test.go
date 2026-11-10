package desktopauth

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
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
