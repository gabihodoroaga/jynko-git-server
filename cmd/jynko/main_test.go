package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gabihodoroaga/jynko-git-server/internal/desktopauth"
)

func buildTestJWT(claims map[string]any) string {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	raw, _ := json.Marshal(claims)
	payload := base64.RawURLEncoding.EncodeToString(raw)
	sig := base64.RawURLEncoding.EncodeToString([]byte("sig"))
	return fmt.Sprintf("%s.%s.%s", hdr, payload, sig)
}

func TestWriteWhoamiMetadataAndUnauthenticated(t *testing.T) {
	ctx := context.Background()
	desktopauth.ResetMetadataTokenCache()
	t.Cleanup(desktopauth.ResetMetadataTokenCache)

	metaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Metadata-Flavor") != "Google" || r.URL.Query().Get("format") != "full" {
			http.Error(w, "invalid metadata request", http.StatusBadRequest)
			return
		}
		aud := r.URL.Query().Get("audience")
		jwt := buildTestJWT(map[string]any{
			"email":          "workload-sa@aparaturafiscala-178410.iam.gserviceaccount.com",
			"email_verified": true,
			"aud":            aud,
			"exp":            time.Now().Add(30 * time.Minute).Unix(),
		})
		_, _ = w.Write([]byte(jwt))
	}))
	defer metaSrv.Close()

	t.Setenv("HOME", t.TempDir())
	t.Setenv("GCE_METADATA_HOST", metaSrv.URL)
	t.Setenv("JYNKO_IAP_AUDIENCE", "/projects/32362200361/locations/europe-west3/services/jynko-git-server-dev")

	var out bytes.Buffer
	if err := writeWhoami(ctx, &out); err != nil {
		t.Fatalf("writeWhoami in metadata mode failed: %v", err)
	}
	got := out.String()
	for _, want := range []string{
		"Authenticated User : workload-sa@aparaturafiscala-178410.iam.gserviceaccount.com",
		"OIDC Audience      : /projects/32362200361/locations/europe-west3/services/jynko-git-server-dev",
		"Auth Source        : GCE/GKE Metadata Server (Workload Identity)",
		"ID Token Status    : Valid",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected whoami output to contain %q, got:\n%s", want, got)
		}
	}

	// Unreachable metadata server + no auth.json returns non-nil error mentioning 'jynko login'
	desktopauth.ResetMetadataTokenCache()
	metaSrv.Close()
	out.Reset()
	err := writeWhoami(ctx, &out)
	if err == nil || !strings.Contains(err.Error(), "jynko login") {
		t.Fatalf("expected error mentioning 'jynko login', got %v", err)
	}
}
