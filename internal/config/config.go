package config

import (
	"os"
	"strconv"
	"time"
)

// Config holds the runtime configuration for the Git Cloud Server.
type Config struct {
	Port                string
	GCPProjectID        string
	FirestoreDatabase   string
	GCSBucket           string
	TmpReposDir         string
	MaxTmpCacheMB       int64
	CompactionThreshold int
	WriteLeaseDuration  time.Duration
	IAPAudience         string
	AllowDevAuth        bool
	DevUserEmail        string
	UseInMemoryStore    bool
	LocalGCSDir         string
}

// LoadFromEnv loads configuration from environment variables with sensible defaults.
func LoadFromEnv() *Config {
	cfg := &Config{
		Port:                getEnv("PORT", "8084"),
		GCPProjectID:        getEnv("GCP_PROJECT_ID", ""),
		FirestoreDatabase:   getEnv("FIRESTORE_DATABASE", "(default)"),
		GCSBucket:           getEnv("GCS_BUCKET", ""),
		TmpReposDir:         getEnv("TMP_REPOS_DIR", "/tmp/git-cloud-repos"),
		MaxTmpCacheMB:       getEnvInt64("MAX_TMP_CACHE_MB", 750),
		CompactionThreshold: int(getEnvInt64("PACK_COMPACTION_THRESHOLD", 10)),
		WriteLeaseDuration:  time.Duration(getEnvInt64("WRITE_LEASE_SECONDS", 30)) * time.Second,
		IAPAudience:         getEnv("IAP_AUDIENCE", ""),
		AllowDevAuth:        getEnvBool("ALLOW_DEV_AUTH", false),
		DevUserEmail:        getEnv("DEV_USER_EMAIL", "dev@localhost"),
		UseInMemoryStore:    getEnvBool("USE_IN_MEMORY_STORE", false),
		LocalGCSDir:         getEnv("LOCAL_GCS_DIR", "/tmp/git-cloud-gcs"),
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
