package desktopauth

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
