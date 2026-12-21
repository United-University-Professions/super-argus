// Command argus runs the Argus log server.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/joho/godotenv"
	"gorm.io/gorm"

	"github.com/cragone/Super-Argus/internal/api"
	"github.com/cragone/Super-Argus/internal/auth"
	"github.com/cragone/Super-Argus/internal/chunk"
	"github.com/cragone/Super-Argus/internal/config"
	"github.com/cragone/Super-Argus/internal/db"
	"github.com/cragone/Super-Argus/internal/index"
	"github.com/cragone/Super-Argus/internal/ingest"
	"github.com/cragone/Super-Argus/internal/metrics"
	"github.com/cragone/Super-Argus/internal/notify"
	"github.com/cragone/Super-Argus/internal/query"
	"github.com/cragone/Super-Argus/internal/retention"
	"github.com/cragone/Super-Argus/internal/ruler"
	"github.com/cragone/Super-Argus/internal/tail"
	"github.com/cragone/Super-Argus/internal/wal"
	"github.com/cragone/Super-Argus/internal/webui"
)

// loadDotEnv loads the nearest .env found in the working directory or any
// parent. Variables already set in the environment are not overridden.
func loadDotEnv() {
	dir, err := os.Getwd()
	if err != nil {
		return
	}
	for {
		p := filepath.Join(dir, ".env")
		if _, err := os.Stat(p); err == nil {
			_ = godotenv.Load(p)
			return
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return
		}
		dir = parent
	}
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	loadDotEnv()
	if len(os.Args) > 1 {
		os.Exit(runCommand(os.Args[1], os.Args[2:], log))
	}
	cfg, err := config.Load()
	if err != nil {
		log.Error("config", "err", err)
		os.Exit(1)
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		log.Error("data dir", "err", err)
		os.Exit(1)
	}
	g, err := db.Open(cfg.DBDSN)
	if err != nil {
		log.Error("db open", "err", err)
		os.Exit(1)
	}
	if err := db.Migrate(g); err != nil {
		log.Error("migrate", "err", err)
		os.Exit(1)
	}
	authProvider, err := buildAuthProvider(cfg, g)
	if err != nil {
		log.Error("auth provider", "err", err)
		os.Exit(1)
	}
	if cfg.AuthProvider == "env" {
		// Seeding a local admin only makes sense for the built-in provider;
		// an external auth service (e.g. uup-auth) owns its own users.
		if err := auth.SeedAdmin(g, cfg.AdminEmail, cfg.AdminPassword, log); err != nil {
			log.Error("seed admin", "err", err)
			os.Exit(1)
		}
	}

	w, err := wal.Open(filepath.Join(cfg.DataDir, "wal"), time.Duration(cfg.WALSyncMS)*time.Millisecond)
	if err != nil {
		log.Error("wal open", "err", err)
		os.Exit(1)
	}
	var store chunk.Store
	switch cfg.ChunkStore {
	case "s3":
		s3store, err := chunk.NewS3Store(context.Background(), chunk.S3Config{
			Bucket:   cfg.S3Bucket,
			Region:   cfg.S3Region,
			Endpoint: cfg.S3Endpoint,
			Prefix:   cfg.S3Prefix,
		})
		if err != nil {
			log.Error("s3 chunk store", "err", err)
			os.Exit(1)
		}
		store = s3store
	default:
		store = chunk.NewLocalStore(filepath.Join(cfg.DataDir, "chunks"))
	}
	ix := index.New(g)
	ecfg := ingest.DefaultEngineConfig()
	ecfg.Log = log
	reg := metrics.NewRegistry()
	mset := metrics.NewSet(reg)
	ecfg.Metrics = mset
	eng := ingest.NewEngine(w, ix, store, ecfg)
	hub := tail.New(tail.Config{PerUser: cfg.TailPerUser, Max: cfg.TailMax, Buffer: tail.DefaultConfig().Buffer})
	eng.SetPublisher(hub)
	if err := eng.Recover(); err != nil {
		log.Error("wal recover", "err", err)
		os.Exit(1)
	}
	limits := ingest.DefaultLimits()
	limits.MaxStreamsPerKey = cfg.MaxStreams
	limits.DefaultLinesPerSec = cfg.RateLines
	limits.BytesPerSec = cfg.RateBytes

	registerGauges(reg, cfg.DataDir, eng, w, hub)

	policy, err := ingest.ParsePolicy(cfg.Redact, cfg.Sample)
	if err != nil {
		log.Error("ingest policy", "err", err)
		os.Exit(1)
	}

	bg, stopBG := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); eng.Run(bg) }()
	jan := &retention.Janitor{Index: ix, Store: store, Days: cfg.RetentionDays, Log: log}
	go func() { defer wg.Done(); jan.Run(bg, time.Hour) }()

	wg.Add(1)
	sweep := &ingest.Sweeper{DB: g}
	go func() { defer wg.Done(); sweep.Run(bg, 15*time.Second) }()

	ql := query.DefaultLimits()
	ql.MaxMetricRange = cfg.QueryMetricRange
	ql.Workers = cfg.QueryWorkers
	ql.MaxRange, ql.MaxBytesScanned, ql.Timeout, ql.PerUserConcurrency = cfg.QueryMaxRange, cfg.QueryMaxBytes, cfg.QueryTimeout, cfg.QueryConc

	qsvc := query.NewService(g, store, eng, ql)
	sealer := notify.NewSealer(cfg.JWTSecret)
	notifier := &notify.Router{
		Webhook:  &notify.Webhook{Sealer: sealer},
		Email:    &notify.Email{Sealer: sealer},
		SMS:      &notify.SMS{Sealer: sealer},
		SendGrid: &notify.SendGrid{Sealer: sealer},
	}
	rl := &ruler.Ruler{
		DB: g, Notifier: notifier, Log: log,
		Query: func(ctx context.Context, req query.MetricRequest) (*query.MetricResult, error) {
			return qsvc.Metric(ctx, "ruler", req)
		},
		Logs: func(ctx context.Context, req query.Request) (*query.Result, error) {
			return qsvc.Range(ctx, "ruler", req)
		},
		Go: func(f func()) {
			wg.Add(1)
			go func() { defer wg.Done(); f() }()
		},
	}
	wg.Add(1)
	go func() { defer wg.Done(); rl.Run(bg) }()

	draining := make(chan struct{})
	handler := api.NewRouter(&api.Server{
		Draining:       draining,
		DB:             g,
		AuthProvider:   authProvider,
		AuthMode:       cfg.AuthProvider,
		AuthSSOBaseURL: cfg.AuthSSOBaseURL,
		Ingest:         newIngest(g, eng, ix, limits, policy, mset),
		Query:          qsvc,
		Sealer:         sealer,
		Notifier:       notifier,
		Metrics:        mset,
		MetricsToken:   cfg.MetricsToken,
		Web:            webui.Handler(),
		Tail:           hub,
		Index:          ix,
		CORSOrigins:    api.ParseOrigins(cfg.CORSOrigins),
	})
	srv := &http.Server{Addr: cfg.HTTPAddr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		log.Info("listening", "addr", cfg.HTTPAddr, "tls", cfg.TLSCert != "")
		var err error
		if cfg.TLSCert != "" {
			err = srv.ListenAndServeTLS(cfg.TLSCert, cfg.TLSKey)
		} else {
			err = srv.ListenAndServe()
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("server", "err", err)
			os.Exit(1)
		}
	}()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	log.Info("shutting down")
	// Order matters: end live tails, stop accepting and drain in-flight pushes,
	// stop the janitor/ruler/flush loops, then flush heads and close the WAL.
	close(draining)
	sctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		log.Warn("http drain incomplete", "err", err)
	}
	stopBG()
	wg.Wait()
	if err := eng.Close(); err != nil { // flush head chunks, close WAL
		log.Error("shutdown flush", "err", err)
		os.Exit(1)
	}
}

// buildAuthProvider selects the human-session auth implementation per
// ARGUS_AUTH_PROVIDER: "env" (default) is the built-in local users table;
// "uup-auth" delegates to the external auth service config.Load already
// validated AUTHENTICATION_URI is set for.
func buildAuthProvider(cfg *config.Config, g *gorm.DB) (auth.Provider, error) {
	switch cfg.AuthProvider {
	case "uup-auth":
		return auth.NewSSOProvider(cfg.AuthSSOBaseURL), nil
	default:
		return auth.NewEnvProvider(g, auth.NewTokenManager(cfg.JWTSecret)), nil
	}
}

func newIngest(g *gorm.DB, eng *ingest.Engine, ix *index.Index, l ingest.Limits, p *ingest.Policy, m *metrics.Set) *ingest.Handler {
	h := ingest.NewHandler(g, eng, ix, l)
	h.Policy = p
	h.Metrics = m
	return h
}
