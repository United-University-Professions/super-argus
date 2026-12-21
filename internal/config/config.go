// Package config loads Argus configuration from environment variables.
package config

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// Config holds runtime settings.
type Config struct {
	DataDir       string
	HTTPAddr      string
	DBDSN         string
	RetentionDays int
	JWTSecret     string
	AdminEmail    string
	AdminPassword string
	// AuthProvider selects how human/admin sessions are authenticated:
	// "env" (default) is the built-in local users table + password login;
	// "uup-auth" delegates to the external auth service at AuthSSOBaseURL.
	AuthProvider     string
	AuthSSOBaseURL   string // ARGUS_AUTH_PROVIDER=uup-auth: AUTHENTICATION_URI, the auth service's root URL
	WALSyncMS        int
	QueryTimeout     time.Duration
	MaxStreams       int
	RateLines        int // default per-key lines/sec
	RateBytes        int // per-key bytes/sec
	QueryMaxRange    time.Duration
	QueryMaxBytes    int64
	QueryConc        int // concurrent queries per user
	QueryWorkers     int // parallel chunk scanners per query (0 = number of CPUs)
	QueryMetricRange time.Duration
	CORSOrigins      string
	TailPerUser      int
	TailMax          int
	TLSCert          string // ARGUS_TLS_CERT / ARGUS_TLS_KEY: serve HTTPS when both are set
	TLSKey           string
	MetricsToken     string // ARGUS_METRICS_TOKEN: bearer token for /metrics scrapers
	Redact           string // ARGUS_REDACT: email,bearer,card,ip or all
	Sample           string // ARGUS_SAMPLE: service=percent,...
	ChunkStore       string // ARGUS_CHUNK_STORE: local (default) or s3
	S3Bucket         string // ARGUS_S3_BUCKET
	S3Region         string // ARGUS_S3_REGION
	S3Endpoint       string // ARGUS_S3_ENDPOINT: set for MinIO/R2/other S3-compatible services
	S3Prefix         string // ARGUS_S3_PREFIX: optional key prefix within the bucket
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// Load reads configuration from the environment for the server.
func Load() (*Config, error) { return load(true) }

// LoadTool reads configuration for command-line tools such as backup, which
// do not need the JWT secret.
func LoadTool() (*Config, error) { return load(false) }

func load(needSecret bool) (*Config, error) {
	c := &Config{
		DataDir:        env("ARGUS_DATA_DIR", "./data"),
		HTTPAddr:       env("ARGUS_HTTP_ADDR", ":8080"),
		RetentionDays:  envInt("ARGUS_RETENTION_DAYS", 14),
		JWTSecret:      os.Getenv("ARGUS_JWT_SECRET"),
		AdminEmail:     os.Getenv("ARGUS_ADMIN_EMAIL"),
		AdminPassword:  os.Getenv("ARGUS_ADMIN_PASSWORD"),
		AuthProvider:   env("ARGUS_AUTH_PROVIDER", "env"),
		AuthSSOBaseURL: os.Getenv("AUTHENTICATION_URI"),
		WALSyncMS:      envInt("ARGUS_WAL_SYNC_MS", 200),
		MaxStreams:     envInt("ARGUS_MAX_STREAMS_PER_KEY", 10000),
		RateLines:      envInt("ARGUS_RATE_LINES_PER_SEC", 10000),
		RateBytes:      envInt("ARGUS_RATE_BYTES_PER_SEC", 10<<20),
	}
	d, err := time.ParseDuration(env("ARGUS_QUERY_TIMEOUT", "30s"))
	if err != nil {
		return nil, err
	}
	c.QueryTimeout = d
	if c.QueryMaxRange, err = time.ParseDuration(env("ARGUS_QUERY_MAX_RANGE", "168h")); err != nil {
		return nil, err
	}
	if c.QueryMetricRange, err = time.ParseDuration(env("ARGUS_QUERY_METRIC_MAX_RANGE", "744h")); err != nil {
		return nil, err
	}
	c.QueryMaxBytes = int64(envInt("ARGUS_QUERY_MAX_BYTES_MB", 4096)) << 20
	c.QueryConc = envInt("ARGUS_QUERY_CONCURRENCY", 4)
	c.QueryWorkers = envInt("ARGUS_QUERY_WORKERS", 0)
	c.CORSOrigins = os.Getenv("ARGUS_CORS_ORIGINS")
	c.TailPerUser = envInt("ARGUS_TAIL_PER_USER", 5)
	c.TailMax = envInt("ARGUS_TAIL_MAX", 500)
	c.TLSCert, c.TLSKey = os.Getenv("ARGUS_TLS_CERT"), os.Getenv("ARGUS_TLS_KEY")
	if (c.TLSCert == "") != (c.TLSKey == "") {
		return nil, errors.New("ARGUS_TLS_CERT and ARGUS_TLS_KEY must be set together")
	}
	c.MetricsToken = os.Getenv("ARGUS_METRICS_TOKEN")
	c.Redact = os.Getenv("ARGUS_REDACT")
	c.Sample = os.Getenv("ARGUS_SAMPLE")
	c.DBDSN = env("ARGUS_DB_DSN", "sqlite:"+filepath.Join(c.DataDir, "argus.db"))
	if needSecret && c.JWTSecret == "" {
		return nil, errors.New("ARGUS_JWT_SECRET is required")
	}
	c.ChunkStore = env("ARGUS_CHUNK_STORE", "local")
	c.S3Bucket = os.Getenv("ARGUS_S3_BUCKET")
	c.S3Region = os.Getenv("ARGUS_S3_REGION")
	c.S3Endpoint = os.Getenv("ARGUS_S3_ENDPOINT")
	c.S3Prefix = os.Getenv("ARGUS_S3_PREFIX")
	switch c.ChunkStore {
	case "local":
	case "s3":
		if c.S3Bucket == "" {
			return nil, errors.New("ARGUS_S3_BUCKET is required when ARGUS_CHUNK_STORE=s3")
		}
	default:
		return nil, errors.New("ARGUS_CHUNK_STORE must be local or s3")
	}
	switch c.AuthProvider {
	case "env":
	case "uup-auth":
		if c.AuthSSOBaseURL == "" {
			return nil, errors.New("AUTHENTICATION_URI is required when ARGUS_AUTH_PROVIDER=uup-auth")
		}
	default:
		return nil, errors.New("ARGUS_AUTH_PROVIDER must be env or uup-auth")
	}
	return c, nil
}
