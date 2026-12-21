// Package api contains the HTTP router, middleware and handlers.
package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/cragone/Super-Argus/internal/auth"
	"github.com/cragone/Super-Argus/internal/index"
	"github.com/cragone/Super-Argus/internal/ingest"
	"github.com/cragone/Super-Argus/internal/metrics"
	"github.com/cragone/Super-Argus/internal/models"
	"github.com/cragone/Super-Argus/internal/notify"
	"github.com/cragone/Super-Argus/internal/query"
	"github.com/cragone/Super-Argus/internal/tail"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"gorm.io/gorm"
)

// Server holds handler dependencies.
type Server struct {
	DB *gorm.DB
	// AuthProvider authenticates human sessions (login/refresh/bearer-token
	// checks). Never nil in a running server -- cmd/argus builds one from
	// config (auth.EnvProvider by default, auth.SSOProvider when an external
	// auth service is configured).
	AuthProvider auth.Provider
	// AuthMode and AuthSSOBaseURL describe AuthProvider for GET /auth/config,
	// so the web UI's login page knows whether to show the local email/password
	// form or redirect to uup-auth's hosted sign-in. Purely informational --
	// AuthProvider itself is still what Authenticate/Login/Refresh consult.
	AuthMode       string
	AuthSSOBaseURL string
	// Ingest serves POST /api/v1/ingest/push (API-key auth). Nil disables the route.
	Ingest *ingest.Handler
	// Query serves the query routes. Nil disables them.
	Query *query.Service
	// Tail and Index enable GET /tail (live tail). Both must be set.
	Tail  *tail.Hub
	Index *index.Index
	// Web serves the embedded web UI for non-API paths. Nil disables it.
	Web http.Handler
	// Sealer encrypts channel secrets; Notifier delivers alert notifications
	// (used by POST /channels/{id}/test). Nil Notifier disables testing.
	Sealer   *notify.Sealer
	Notifier notify.Notifier
	// Metrics enables GET /metrics; MetricsToken optionally lets a scraper
	// authenticate with a static bearer token instead of an admin session.
	Metrics      *metrics.Set
	MetricsToken string
	// ReadyChecks are extra probes for GET /readyz (the database is always checked).
	ReadyChecks []ReadyCheck
	// Draining is closed when the server begins shutting down so long-lived
	// streams (live tail) end instead of holding up the drain. Nil is fine.
	Draining <-chan struct{}
	guard    *loginGuard
	// CORSOrigins lists browser origins allowed to call the API cross-origin.
	CORSOrigins []string
}

// NewRouter builds the HTTP router.
func NewRouter(s *Server) http.Handler {
	if s.guard == nil {
		s.guard = newLoginGuard()
	}
	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.Recoverer, CORS(s.CORSOrigins))
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Get("/readyz", s.readyz)
	if s.Ingest != nil {
		// The path stock Loki clients (Promtail, Alloy, Fluent Bit) default to.
		r.Post("/loki/api/v1/push", s.Ingest.Loki)
	}
	if s.Metrics != nil {
		r.Method(http.MethodGet, "/metrics", s.metricsHandler())
	}

	r.Route("/api/v1", func(r chi.Router) {
		r.Post("/auth/login", s.login)
		r.Post("/auth/refresh", s.refresh)
		r.Post("/auth/logout", s.logout)
		r.Get("/auth/config", s.authConfig)
		r.Get("/openapi.yaml", serveOpenAPI)
		if s.Ingest != nil {
			r.Post("/ingest/push", s.Ingest.Push)
			r.Post("/ingest/loki", s.Ingest.Loki)
			r.Post("/ingest/liveness", s.Ingest.Liveness)
		}
		// Agent command channel: authenticated by API key, not a user session.
		r.Get("/agent/actions/pending", s.agentPending)
		r.Post("/agent/actions/{id}/claim", s.agentClaim)
		r.Post("/agent/actions/{id}/result", s.agentResult)

		r.Group(func(r chi.Router) {
			r.Use(s.Authenticate)
			r.With(RequireRole(models.RoleViewer)).Get("/me", s.me)
			if s.Query != nil {
				r.Group(func(r chi.Router) {
					r.Use(RequireRole(models.RoleViewer))
					r.Get("/query/range", s.queryRange)
					r.Get("/query/metric", s.queryMetric)
					r.Get("/labels", s.labelNames)
					r.Get("/labels/{name}/values", s.labelValues)
					r.Get("/services", s.listServices)
				})
			}
			r.Group(func(r chi.Router) {
				r.Use(RequireRole(models.RoleViewer))
				r.Get("/saved-queries", s.listSavedQueries)
				r.Get("/dashboards", s.listDashboards)
				r.Get("/dashboards/{id}", s.getDashboard)
				r.Get("/alert-rules", s.listAlertRules)
				r.Get("/alert-rules/{id}", s.getAlertRule)
				r.Get("/alert-events", s.listAlertEvents)
			})
			r.Group(func(r chi.Router) {
				r.Use(RequireRole(models.RoleEditor))
				r.Post("/saved-queries", s.createSavedQuery)
				r.Put("/saved-queries/{id}", s.updateSavedQuery)
				r.Delete("/saved-queries/{id}", s.deleteSavedQuery)
				r.Post("/dashboards", s.createDashboard)
				r.Put("/dashboards/{id}", s.updateDashboard)
				r.Delete("/dashboards/{id}", s.deleteDashboard)
				r.Post("/dashboards/{id}/panels", s.createPanel)
				r.Put("/dashboards/{id}/panels/{panelId}", s.updatePanel)
				r.Delete("/dashboards/{id}/panels/{panelId}", s.deletePanel)
				r.Post("/alert-rules", s.createAlertRule)
				r.Put("/alert-rules/{id}", s.updateAlertRule)
				r.Delete("/alert-rules/{id}", s.deleteAlertRule)
				r.Get("/channels", s.listChannels)
			})
			if s.Tail != nil && s.Index != nil {
				r.With(RequireRole(models.RoleViewer)).Get("/tail", s.tailStream)
			}

			r.Group(func(r chi.Router) {
				r.Use(RequireRole(models.RoleAdmin))
				r.Get("/api-keys", s.listAPIKeys)
				r.Post("/api-keys", s.createAPIKey)
				r.Delete("/api-keys/{id}", s.revokeAPIKey)
				r.Post("/services/{name}/restart", s.requestRestart)
				r.Get("/services/{name}/restart-targets", s.restartTargets)
				r.Get("/actions", s.listActions)
				r.Get("/actions/{id}", s.getAction)
			})
			// Channel writes: a human admin session, or a non-root API key
			// scoped to editor (see RequireAdminOrAPIKeyEditor).
			r.Group(func(r chi.Router) {
				r.Use(RequireAdminOrAPIKeyEditor)
				r.Post("/channels", s.createChannel)
				r.Put("/channels/{id}", s.updateChannel)
				r.Delete("/channels/{id}", s.deleteChannel)
				r.Post("/channels/{id}/test", s.testChannel)
			})
		})
	})
	r.NotFound(func(w http.ResponseWriter, req *http.Request) {
		if s.Web == nil || strings.HasPrefix(req.URL.Path, "/api/") || req.URL.Path == "/healthz" || req.URL.Path == "/readyz" || req.URL.Path == "/metrics" {
			writeError(w, http.StatusNotFound, "not_found", "no such route")
			return
		}
		s.Web.ServeHTTP(w, req)
	})
	return r
}

type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, errorBody{errorDetail{code, msg}})
}
