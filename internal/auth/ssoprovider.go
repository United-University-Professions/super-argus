package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cragone/Super-Argus/internal/models"
)

// SSOProvider authenticates against a central auth service (uup-auth): it
// asks the service's check_session endpoint, on every call, whether a bearer
// token names an active session admitted to this provider's System. uup-auth
// is the source of truth, so a role change or revocation made there takes
// effect on the very next request. Argus never sees a password and never
// issues its own tokens under this provider, so Login and Refresh always
// return ErrUnsupported.
type SSOProvider struct {
	// BaseURL is the authentication service root, e.g. "https://auth.internal".
	BaseURL string
	// System is the slug this deployment is registered under in uup-auth's
	// systems table ("argus").
	System string
	HTTP   *http.Client
}

// NewSSOProvider returns a Provider that delegates to the uup-auth service at
// baseURL for the "argus" system.
func NewSSOProvider(baseURL string) *SSOProvider {
	return &SSOProvider{
		BaseURL: strings.TrimRight(baseURL, "/"),
		System:  "argus",
		HTTP:    &http.Client{Timeout: 10 * time.Second},
	}
}

type checkSessionResponse struct {
	Email   string   `json:"email"`
	Roles   []string `json:"roles"`
	IsAdmin bool     `json:"is_admin"`
}

// bestRole picks the highest Argus role a uup-auth check_session response
// implies: is_admin outranks any per-system role; otherwise it's the highest
// of the system's own roles (named "admin"/"editor"/"viewer" to map 1:1 onto
// models.RoleAdmin/RoleEditor/RoleViewer) the response lists.
func bestRole(resp checkSessionResponse) string {
	if resp.IsAdmin {
		return models.RoleAdmin
	}
	best := ""
	for _, r := range resp.Roles {
		if models.RoleRank(r) > models.RoleRank(best) {
			best = r
		}
	}
	return best
}

// Authenticate asks uup-auth whether token names an active session admitted
// to this System, and maps the roles it holds there onto an Argus role.
func (p *SSOProvider) Authenticate(ctx context.Context, token string) (Identity, time.Time, error) {
	endpoint := p.BaseURL + "/auth/check_session?system=" + url.QueryEscape(p.System)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Identity{}, time.Time{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := p.HTTP.Do(req)
	if err != nil {
		return Identity{}, time.Time{}, fmt.Errorf("uup-auth check_session: %w", err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusForbidden:
		// Authenticated with uup-auth, but not admitted to the "argus"
		// system: no role here, same as any other unrecognized token.
		return Identity{}, time.Time{}, ErrInvalidCredentials
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return Identity{}, time.Time{}, fmt.Errorf("uup-auth check_session: unexpected status %s", resp.Status)
	}

	var cs checkSessionResponse
	if err := json.NewDecoder(resp.Body).Decode(&cs); err != nil {
		return Identity{}, time.Time{}, fmt.Errorf("uup-auth check_session: decode response: %w", err)
	}
	if strings.TrimSpace(cs.Email) == "" {
		return Identity{}, time.Time{}, ErrInvalidCredentials
	}
	role := bestRole(cs)
	if models.RoleRank(role) == 0 {
		return Identity{}, time.Time{}, ErrInvalidCredentials
	}
	// uup-auth owns session lifetime, not Argus, so there is no access-token
	// expiry of its own to report here; a zero Expires tells tail.go not to
	// force-end the stream (see its IsZero check).
	return Identity{UserID: cs.Email, Email: cs.Email, Role: role}, time.Time{}, nil
}

// Login always fails: uup-auth owns credential checking and session
// issuance, so Argus never accepts a password directly under this provider.
func (p *SSOProvider) Login(context.Context, string, string) (Session, error) {
	return Session{}, ErrUnsupported
}

// Refresh always fails: there is no Argus-issued refresh token to exchange
// under this provider; the caller's uup-auth session is refreshed there.
func (p *SSOProvider) Refresh(context.Context, string) (Session, error) {
	return Session{}, ErrUnsupported
}
