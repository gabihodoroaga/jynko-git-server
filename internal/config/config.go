package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds the runtime configuration for the Git Cloud Server.
type Config struct {
	Port                string
	GCPProjectID        string
	FirestoreDatabase   string
	ProjectPrefix       string
	EnvPrefix           string
	GCSBucket           string
	TmpReposDir         string
	MaxTmpCacheMB         int64
	CompactionThreshold   int
	WriteLeaseDuration    time.Duration
	PackDeleteGracePeriod time.Duration
	IAPAudience           string
	AllowedOIDCAudiences []string
	AllowedCORSOrigins   []string
	// TrustedAgentEmails lists service accounts allowed to attribute MCP pull request actions to a person
	// with `on_behalf_of` (GITS-32), e.g. the Scion agent account.
	TrustedAgentEmails []string
	AllowDevAuth         bool
	DevUserEmail        string
	UseInMemoryStore    bool
	LocalGCSDir         string
	LocalMetadataFile   string
	SPADistDir          string
	LogLevel                 string
	EnableTracing            bool
	CloudBuildRegion         string
	CloudBuildServiceAccount string
	CloudBuildBaseURL        string
	CloudBuildIAPAudience    string
}

// NormalizeEnvPrefix maps common environment names ("development", "staging", "production", "prod")
// to their canonical 3-letter prefix ("dev", "stg", "prd").
func NormalizeEnvPrefix(raw string) string {
	clean := strings.ToLower(strings.Trim(strings.TrimSpace(raw), "-_"))
	switch clean {
	case "", "dev", "development", "local":
		return "dev"
	case "stg", "stage", "staging":
		return "stg"
	case "prd", "prod", "production":
		return "prd"
	default:
		return clean
	}
}

// RootCollection returns the prefixed Firestore root collection name
// (`<projectPrefix>-<envPrefix>-<baseName>`, e.g. `jg-dev-repositories`, `jg-stg-repositories`, `jg-prd-repositories`).
func (c *Config) RootCollection(baseName string) string {
	proj := strings.ToLower(strings.Trim(strings.TrimSpace(c.ProjectPrefix), "-_"))
	if proj == "" {
		proj = "jg"
	}
	env := NormalizeEnvPrefix(c.EnvPrefix)
	base := strings.Trim(strings.TrimSpace(baseName), "-_")
	return fmt.Sprintf("%s-%s-%s", proj, env, base)
}

// Validate checks that required production storage settings are consistent and prevents
// pairing persistent Cloud Firestore metadata with ephemeral `/tmp` packfile storage.
func (c *Config) Validate() error {
	if !c.UseInMemoryStore {
		if strings.TrimSpace(c.GCPProjectID) == "" {
			return errors.New("GCP_PROJECT_ID is required when USE_IN_MEMORY_STORE=false")
		}
		if strings.TrimSpace(c.GCSBucket) == "" {
			return errors.New("GCS_BUCKET is required when USE_IN_MEMORY_STORE=false (refusing to pair Cloud Firestore with ephemeral local packfile storage)")
		}
	}
	for _, origin := range c.AllowedCORSOrigins {
		if strings.TrimSpace(origin) == "*" {
			return errors.New("ALLOWED_CORS_ORIGINS cannot contain wildcard '*' when credentialed requests are enabled")
		}
	}
	return nil
}

// LoadFromEnv loads configuration from environment variables with sensible defaults.
func LoadFromEnv() *Config {
	localGCSDir := getEnv("LOCAL_GCS_DIR", "/tmp/git-cloud-gcs")
	envPrefix := getEnv("ENV_PREFIX", getEnv("APP_ENV", "dev"))
	rawBucket := strings.TrimSpace(getEnv("GCS_BUCKET", ""))
	rawBucket = strings.TrimPrefix(rawBucket, "gs://")
	rawBucket = strings.Trim(rawBucket, "/")

	cfg := &Config{
		Port:                 getEnv("PORT", "8084"),
		GCPProjectID:         strings.TrimSpace(getEnv("GCP_PROJECT_ID", "")),
		FirestoreDatabase:    getEnv("FIRESTORE_DATABASE", "(default)"),
		ProjectPrefix:        getEnv("PROJECT_PREFIX", "jg"),
		EnvPrefix:            NormalizeEnvPrefix(envPrefix),
		GCSBucket:            rawBucket,
		TmpReposDir:         getEnv("TMP_REPOS_DIR", "/tmp/git-cloud-repos"),
		MaxTmpCacheMB:         getEnvInt64("MAX_TMP_CACHE_MB", 750),
		CompactionThreshold:   int(getEnvInt64("PACK_COMPACTION_THRESHOLD", 10)),
		WriteLeaseDuration:    time.Duration(getEnvInt64("WRITE_LEASE_SECONDS", 90)) * time.Second,
		PackDeleteGracePeriod: time.Duration(getEnvInt64("PACK_DELETE_GRACE_SECONDS", 300)) * time.Second,
		IAPAudience:           strings.TrimSpace(getEnv("IAP_AUDIENCE", "")),
		AllowedOIDCAudiences: getEnvCSV("ALLOWED_OIDC_AUDIENCES"),
		AllowedCORSOrigins:   getEnvCSV("ALLOWED_CORS_ORIGINS"),
		TrustedAgentEmails:   getEnvCSV("TRUSTED_AGENT_EMAILS"),
		AllowDevAuth:         getEnvBool("ALLOW_DEV_AUTH", false),
		DevUserEmail:        getEnv("DEV_USER_EMAIL", "dev@localhost"),
		UseInMemoryStore:    getEnvBool("USE_IN_MEMORY_STORE", false),
		LocalGCSDir:         localGCSDir,
		LocalMetadataFile:   getEnv("LOCAL_METADATA_FILE", localGCSDir+"/metadata.json"),
		SPADistDir:          getEnv("SPA_DIST_DIR", "./web/dist/web/browser"),
		LogLevel:                 getEnv("LOG_LEVEL", "INFO"),
		EnableTracing:            getEnvBool("ENABLE_CLOUD_TRACE", false),
		CloudBuildRegion:         strings.TrimSpace(getEnv("CLOUDBUILD_REGION", "europe-west3")),
		CloudBuildServiceAccount: strings.TrimSpace(getEnv("CLOUDBUILD_SERVICE_ACCOUNT", "")),
		CloudBuildBaseURL:        strings.TrimRight(strings.TrimSpace(getEnv("CLOUDBUILD_BASE_URL", "")), "/"),
		CloudBuildIAPAudience:    strings.TrimSpace(getEnv("CLOUDBUILD_IAP_AUDIENCE", "")),
	}
	if cfg.GCPProjectID == "" {
		cfg.UseInMemoryStore = true
	}
	return cfg
}

func getEnv(key, fallback string) string {
	if val, ok := os.LookupEnv(key); ok && val != "" {
		return val
	}
	return fallback
}

func getEnvInt64(key string, fallback int64) int64 {
	if val, ok := os.LookupEnv(key); ok && val != "" {
		if n, err := strconv.ParseInt(val, 10, 64); err == nil {
			return n
		}
	}
	return fallback
}

func getEnvBool(key string, fallback bool) bool {
	if val, ok := os.LookupEnv(key); ok && val != "" {
		if b, err := strconv.ParseBool(val); err == nil {
			return b
		}
	}
	return fallback
}

func getEnvCSV(key string) []string {
	raw, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(raw) == "" {
		return nil
	}
	seen := make(map[string]bool)
	var out []string
	for _, part := range strings.Split(raw, ",") {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" && !seen[trimmed] {
			seen[trimmed] = true
			out = append(out, trimmed)
		}
	}
	return out
}
