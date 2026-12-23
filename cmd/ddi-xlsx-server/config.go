package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config holds runtime settings injected purely via environment variables so no
// internal endpoints or credentials ever live in the public repository.
type Config struct {
	ListenAddr          string
	BasePath            string
	SiteDir             string
	WorkDir             string
	TransferTTL         time.Duration
	TargetEnv           string
	TargetEnvLabel      string
	S3Endpoint          string
	S3Bucket            string
	S3Prefix            string
	S3Region            string
	S3AccessKey         string
	S3SecretKey         string
	S3PathStyle         bool
	AllowForceUpload    bool
	InternalProxySecret string
	RequireAuthUser     bool
	LoginURL            string
	MaxChunkBytes       int64
	MaxFileBytes        int64
}

func loadConfigFromEnv() Config {
	basePath := normalizeBasePath(envOr("BASE_PATH", "/ddi-xlsx"))
	targetEnv := strings.ToLower(strings.TrimSpace(envOr("TARGET_ENV", "dev")))
	envLabel := strings.TrimSpace(os.Getenv("TARGET_ENV_LABEL"))
	if envLabel == "" {
		switch targetEnv {
		case "prd", "prod", "production":
			envLabel = "운영 환경"
		case "dev", "development":
			envLabel = "개발 환경"
		default:
			envLabel = targetEnv
		}
	}

	ttl := 2 * time.Hour
	if raw := strings.TrimSpace(os.Getenv("TRANSFER_TTL")); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			ttl = d
		}
	}

	proxySecret := strings.TrimSpace(os.Getenv("INTERNAL_PROXY_SECRET"))
	requireAuth := envBool("REQUIRE_AUTH_USER", true)

	return Config{
		ListenAddr:          envOr("LISTEN_ADDR", ":8080"),
		BasePath:            basePath,
		SiteDir:             envOr("SITE_DIR", "./site/public"),
		WorkDir:             envOr("WORK_DIR", filepath.Join(os.TempDir(), "ddi-xlsx-server-work")),
		TransferTTL:         ttl,
		TargetEnv:           targetEnv,
		TargetEnvLabel:      envLabel,
		S3Endpoint:          strings.TrimSpace(os.Getenv("S3_ENDPOINT")),
		S3Bucket:            strings.TrimSpace(os.Getenv("S3_BUCKET")),
		S3Prefix:            strings.Trim(envOr("S3_PREFIX", "walla/inbound"), "/"),
		S3Region:            envOr("S3_REGION", "kr-standard"),
		S3AccessKey:         strings.TrimSpace(os.Getenv("S3_ACCESS_KEY")),
		S3SecretKey:         strings.TrimSpace(os.Getenv("S3_SECRET_KEY")),
		S3PathStyle:         envBool("S3_PATH_STYLE", false),
		AllowForceUpload:    envBool("ALLOW_FORCE_UPLOAD", false),
		InternalProxySecret: proxySecret,
		RequireAuthUser:     requireAuth,
		LoginURL:            strings.TrimSpace(os.Getenv("LOGIN_URL")),
		MaxChunkBytes:       envInt64("MAX_CHUNK_BYTES", 8*1024*1024),
		MaxFileBytes:        envInt64("MAX_FILE_BYTES", 1024*1024*1024),
	}
}

func (c Config) uploadConfigured() bool {
	return c.S3Endpoint != "" && c.S3AccessKey != "" && c.S3SecretKey != ""
}

func normalizeBasePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "/" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return strings.TrimRight(p, "/")
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	switch v {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func envInt64(key string, fallback int64) int64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return fallback
	}
	return n
}
