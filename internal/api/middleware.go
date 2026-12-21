package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/cragone/Super-Argus/internal/auth"
	"github.com/cragone/Super-Argus/internal/ingest"
	"github.com/cragone/Super-Argus/internal/models"
)

type ctxKey struct{}

// Principal is the authenticated caller.
type Principal struct {
	UserID string
	Email  string
	Role   string
	// Expires is when the access token stops being valid (long-lived streams end then).
	// Zero means the provider has no expiry of its own to report (an
	// SSO-backed provider revalidates on every call instead).
	Expires time.Time
	// ViaAPIKey is true when Role came from an API key (X-Argus-Key) rather
	// than a human session's bearer token. RequireAdminOrAPIKeyEditor uses
	// this to grant a scoped, non-root key a narrow exception without
	// changing what a human editor session can do.
	ViaAPIKey bool
}

// PrincipalFrom returns the authenticated principal, if any.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}

// Authenticate requires either a valid access-token bearer or an API key
// (X-Argus-Key) with a management role, and stores the principal in the
// context. A key created without a role (the default -- see createAPIKey)
// stays ingest-only and is refused here.
func (s *Server) Authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if raw := r.Header.Get(ingest.KeyHeader); raw != "" {
			k, ok := s.authenticateAPIKeyRole(raw)
			if !ok {
				writeError(w, http.StatusUnauthorized, "unauthorized", "invalid, revoked, or ingest-only API key")
				return
			}
			ctx := context.WithValue(r.Context(), ctxKey{}, Principal{UserID: "apikey:" + k.ID, Role: k.Role, ViaAPIKey: true})
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		h := r.Header.Get("Authorization")
		tok, ok := strings.CutPrefix(h, "Bearer ")
		if !ok || tok == "" {
			writeError(w, http.StatusUnauthorized, "unauthorized", "missing bearer token")
			return
		}
		id, expires, err := s.AuthProvider.Authenticate(r.Context(), tok)
		if err != nil || models.RoleRank(id.Role) == 0 {
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid or expired token")
			return
		}
		ctx := context.WithValue(r.Context(), ctxKey{}, Principal{UserID: id.UserID, Email: id.Email, Role: id.Role, Expires: expires})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// authenticateAPIKeyRole looks up an API key by its plaintext value and
// returns it only if it carries a management role (viewer or editor); a
// blank-role (ingest-only) or revoked key is rejected.
func (s *Server) authenticateAPIKeyRole(raw string) (models.APIKey, bool) {
	k, err := auth.LookupAPIKey(s.DB, raw)
	if err != nil || models.RoleRank(k.Role) == 0 {
		return models.APIKey{}, false
	}
	s.DB.Model(&models.APIKey{}).Where("id = ?", k.ID).Update("last_used_at", time.Now().UTC())
	return *k, true
}

// RequireRole allows only principals with at least the given role.
func RequireRole(min string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := PrincipalFrom(r.Context())
			if !ok {
				writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
				return
			}
			if models.RoleRank(p.Role) < models.RoleRank(min) {
				writeError(w, http.StatusForbidden, "forbidden", "insufficient role")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireAdminOrAPIKeyEditor allows a human admin session, or an
// API-key-authenticated principal with at least editor rank. API keys are
// capped below admin (createAPIKey rejects "admin"), so this is how a
// scoped, non-root token manages channels without gaining anything else
// admin-gated (restarts, other API keys, the actions log).
func RequireAdminOrAPIKeyEditor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := PrincipalFrom(r.Context())
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
			return
		}
		rank := models.RoleRank(p.Role)
		if rank < models.RoleRank(models.RoleAdmin) && !(p.ViaAPIKey && rank >= models.RoleRank(models.RoleEditor)) {
			writeError(w, http.StatusForbidden, "forbidden", "insufficient role")
			return
		}
		next.ServeHTTP(w, r)
	})
}
