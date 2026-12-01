package config

import (
	"strings"
	"testing"
	"time"
)

func TestConfigLoadAndValidatePreventsEmptyGCSBucketInProduction(t *testing.T) {
	// 1. Local dev mode (no GCP_PROJECT_ID) -> UseInMemoryStore=true, empty GCS_BUCKET is valid
	t.Setenv("GCP_PROJECT_ID", "")
	t.Setenv("USE_IN_MEMORY_STORE", "")
	t.Setenv("GCS_BUCKET", "")
	t.Setenv("WRITE_LEASE_SECONDS", "")
	t.Setenv("PACK_DELETE_GRACE_SECONDS", "")
	devCfg := LoadFromEnv()
	if !devCfg.UseInMemoryStore {
		t.Fatalf("expected UseInMemoryStore=true when GCP_PROJECT_ID is empty")
	}
	if devCfg.WriteLeaseDuration != 90*time.Second {
		t.Fatalf("expected default WriteLeaseDuration=90s, got %v", devCfg.WriteLeaseDuration)
	}
	if devCfg.PackDeleteGracePeriod != 5*time.Minute {
		t.Fatalf("expected default PackDeleteGracePeriod=5m, got %v", devCfg.PackDeleteGracePeriod)
	}
	if devCfg.EnableTracing {
		t.Fatalf("expected default EnableTracing=false")
	}
	if err := devCfg.Validate(); err != nil {
		t.Fatalf("expected local dev config to pass Validate(), got: %v", err)
	}

	// 2. Production Firestore mode with empty GCS_BUCKET -> MUST fail Validate()!
	t.Setenv("GCP_PROJECT_ID", "aparaturafiscala-178410")
	t.Setenv("USE_IN_MEMORY_STORE", "false")
	t.Setenv("GCS_BUCKET", "")
	brokenProdCfg := LoadFromEnv()
	if brokenProdCfg.UseInMemoryStore {
		t.Fatalf("expected UseInMemoryStore=false when GCP_PROJECT_ID is set")
	}
	err := brokenProdCfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "GCS_BUCKET is required") {
		t.Fatalf("expected Validate() to fail when GCS_BUCKET is empty in Firestore mode, got: %v", err)
	}

	// 3. Production Firestore mode with gs:// bucket URI -> strips gs:// and passes Validate()
	t.Setenv("GCS_BUCKET", "gs://aparaturafiscala-178410-jynko-git-packs-prd/")
	t.Setenv("ALLOWED_OIDC_AUDIENCES", " client-a.apps.googleusercontent.com , client-b.apps.googleusercontent.com , client-a.apps.googleusercontent.com ")
	t.Setenv("ENV_PREFIX", "production")
	validProdCfg := LoadFromEnv()
	if validProdCfg.GCSBucket != "aparaturafiscala-178410-jynko-git-packs-prd" {
		t.Fatalf("expected normalized bucket name, got %q", validProdCfg.GCSBucket)
	}
	if err := validProdCfg.Validate(); err != nil {
		t.Fatalf("expected valid production config to pass Validate(), got: %v", err)
	}
	if len(validProdCfg.AllowedOIDCAudiences) != 2 {
		t.Fatalf("expected 2 deduplicated OIDC audiences, got %v", validProdCfg.AllowedOIDCAudiences)
	}
	if got := validProdCfg.RootCollection("repositories"); got != "jg-prd-repositories" {
		t.Fatalf("expected jg-prd-repositories, got %q", got)
	}

	// 4. Wildcard '*' in ALLOWED_CORS_ORIGINS MUST be rejected by Validate() (C-8)
	t.Setenv("ALLOWED_CORS_ORIGINS", "https://app.example.com, *")
	wildcardCorsCfg := LoadFromEnv()
	if err := wildcardCorsCfg.Validate(); err == nil || !strings.Contains(err.Error(), "ALLOWED_CORS_ORIGINS") {
		t.Fatalf("expected wildcard ALLOWED_CORS_ORIGINS to fail Validate(), got: %v", err)
	}

	t.Setenv("ALLOWED_CORS_ORIGINS", "https://app.example.com, http://localhost:4204")
	explicitCorsCfg := LoadFromEnv()
	if err := explicitCorsCfg.Validate(); err != nil {
		t.Fatalf("expected explicit ALLOWED_CORS_ORIGINS to pass Validate(), got: %v", err)
	}

	t.Setenv("ENABLE_TRACING", "true")
	tracedCfg := LoadFromEnv()
	if !tracedCfg.EnableTracing {
		t.Fatalf("expected EnableTracing=true when ENABLE_TRACING=true")
	}
}
