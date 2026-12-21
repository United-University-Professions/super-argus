package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/cragone/Super-Argus/internal/auth"
	"github.com/cragone/Super-Argus/internal/models"
	"github.com/go-chi/chi/v5"
)

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
}

const refreshCookie = "argus_refresh"

// setRefreshCookie lets the web client keep its refresh token out of JavaScript.
func (s *Server) setRefreshCookie(w http.ResponseWriter, r *http.Request, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: refreshCookie, Value: token, Path: "/api/v1/auth", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https", MaxAge: maxAge,
	})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	s.setRefreshCookie(w, r, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

type authConfigResponse struct {
	Provider   string `json:"provider"`
	SSOBaseURL string `json:"sso_base_url,omitempty"`
	SSOSystem  string `json:"sso_system,omitempty"`
}

// authConfig tells the web UI which login flow to render: the local
// email/password form (provider "env"), or a redirect to uup-auth's hosted
// sign-in (provider "uup-auth", using sso_base_url/sso_system).
func (s *Server) authConfig(w http.ResponseWriter, r *http.Request) {
	resp := authConfigResponse{Provider: s.AuthMode}
	if resp.Provider == "" {
		resp.Provider = "env"
	}
	if resp.Provider == "uup-auth" {
		resp.SSOBaseURL = s.AuthSSOBaseURL
		resp.SSOSystem = "argus"
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) writeSession(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	s.setRefreshCookie(w, r, sess.RefreshToken, int(sess.RefreshTTL.Seconds()))
	writeJSON(w, http.StatusOK, tokenResponse{sess.AccessToken, sess.RefreshToken, int(sess.AccessTTL.Seconds())})
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return false
	}
	return true
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decode(w, r, &in) {
		return
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	emailKey, ipKey := "e:"+email, "i:"+clientIP(r)
	if wait := s.guard.retryAfter(emailKey, ipKey); wait > 0 {
		w.Header().Set("Retry-After", retrySeconds(wait))
		writeError(w, http.StatusTooManyRequests, "too_many_attempts", "too many failed sign-in attempts; try again later")
		return
	}
	sess, err := s.AuthProvider.Login(r.Context(), email, in.Password)
	switch {
	case errors.Is(err, auth.ErrUnsupported):
		writeError(w, http.StatusNotFound, "not_found", "password sign-in is disabled for this deployment")
		return
	case errors.Is(err, auth.ErrInvalidCredentials):
		s.guard.fail(emailKey, emailFailLimit)
		s.guard.fail(ipKey, ipFailLimit)
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "invalid username or password")
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal", "lookup failed")
		return
	}
	s.guard.succeed(emailKey) // the IP counter is left to decay so a valid login cannot reset it
	s.writeSession(w, r, sess)
}

func (s *Server) refresh(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RefreshToken string `json:"refresh_token"`
	}
	// The token may come from the body (native clients) or the HttpOnly cookie (web).
	if r.ContentLength != 0 && !decode(w, r, &in) {
		return
	}
	if in.RefreshToken == "" {
		if ck, err := r.Cookie(refreshCookie); err == nil {
			in.RefreshToken = ck.Value
		}
	}
	sess, err := s.AuthProvider.Refresh(r.Context(), in.RefreshToken)
	if errors.Is(err, auth.ErrUnsupported) {
		writeError(w, http.StatusNotFound, "not_found", "token refresh is disabled for this deployment")
		return
	}
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "invalid or expired refresh token")
		return
	}
	s.writeSession(w, r, sess)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	writeJSON(w, http.StatusOK, map[string]string{"id": p.UserID, "email": p.Email, "role": p.Role})
}

type apiKeyView struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	KeyPrefix  string     `json:"key_prefix"`
	Label      string     `json:"label"`
	RateLimit  int        `json:"rate_limit"`
	Role       string     `json:"role"`
	LastUsedAt *time.Time `json:"last_used_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
	CreatedAt  time.Time  `json:"created_at"`
}

func viewKey(k models.APIKey) apiKeyView {
	return apiKeyView{k.ID, k.Name, k.KeyPrefix, k.Label, k.RateLimit, k.Role, k.LastUsedAt, k.RevokedAt, k.CreatedAt}
}

func (s *Server) listAPIKeys(w http.ResponseWriter, _ *http.Request) {
	var ks []models.APIKey
	if err := s.DB.Order("created_at desc").Find(&ks).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "query failed")
		return
	}
	out := make([]apiKeyView, 0, len(ks))
	for _, k := range ks {
		out = append(out, viewKey(k))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) createAPIKey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name          string         `json:"name"`
		Label         string         `json:"label"`
		RateLimit     int            `json:"rate_limit"`
		AllowedLabels map[string]any `json:"allowed_labels"`
		Role          string         `json:"role"`
	}
	if !decode(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.Name) == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "name is required")
		return
	}
	// "" (the default) is ingest-only; "admin" is refused outright so an API
	// key can never be elevated to root.
	if in.Role != "" && in.Role != models.RoleViewer && in.Role != models.RoleEditor {
		writeError(w, http.StatusBadRequest, "bad_request", "role must be empty, viewer, or editor")
		return
	}
	key, prefix, hash, err := auth.GenerateAPIKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "key generation failed")
		return
	}
	allowed := "{}"
	if in.AllowedLabels != nil {
		b, _ := json.Marshal(in.AllowedLabels)
		allowed = string(b)
	}
	k := models.APIKey{Name: in.Name, KeyHash: hash, KeyPrefix: prefix, Label: in.Label, AllowedLabels: allowed,
		RateLimit: in.RateLimit, Role: in.Role}
	if err := s.DB.Create(&k).Error; err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not store key")
		return
	}
	// The plaintext key is shown exactly once.
	writeJSON(w, http.StatusCreated, struct {
		apiKeyView
		Key string `json:"key"`
	}{viewKey(k), key})
}

func (s *Server) revokeAPIKey(w http.ResponseWriter, r *http.Request) {
	res := s.DB.Model(&models.APIKey{}).Where("id = ? AND revoked_at IS NULL", chi.URLParam(r, "id")).
		Update("revoked_at", time.Now().UTC())
	if res.Error != nil {
		writeError(w, http.StatusInternalServerError, "internal", "revoke failed")
		return
	}
	if res.RowsAffected == 0 {
		writeError(w, http.StatusNotFound, "not_found", "no active key with that id")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
