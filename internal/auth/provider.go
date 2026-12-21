package auth

import (
	"context"
	"errors"
	"time"
)

// ErrUnsupported is returned by a Provider for a capability it doesn't offer
// (an SSO-backed provider never accepts a local password, for instance).
var ErrUnsupported = errors.New("not supported by this auth provider")

// Identity is a verified human principal: who they are, and what role they
// hold, as of this check. A Provider computes it fresh each call rather than
// baking it into an opaque token, so a role grant revoked upstream (e.g. in
// uup-auth) takes effect on the very next request.
type Identity struct {
	UserID string
	Email  string
	Role   string
}

// Session is what a successful Login or Refresh hands back: the identity,
// the two tokens to give the caller, and how long each is good for (so the
// HTTP layer can set expires_in and the refresh cookie's Max-Age without
// knowing a provider's internal token format).
type Session struct {
	Identity     Identity
	AccessToken  string
	AccessTTL    time.Duration
	RefreshToken string
	RefreshTTL   time.Duration
}

// Provider authenticates human sessions. API keys (ingest, the agent command
// channel) are not part of this interface: middleware.Authenticate checks
// X-Argus-Key itself, before ever consulting a Provider.
type Provider interface {
	// Login verifies credentials and returns a new Session. Only meaningful
	// for a password-accepting provider (EnvProvider); an SSO-backed
	// provider returns ErrUnsupported so POST /auth/login fails obviously
	// (404) instead of looking broken.
	Login(ctx context.Context, email, password string) (Session, error)

	// Authenticate validates a bearer access token and returns the identity
	// it names, along with when that access token stops being valid (so a
	// long-lived stream can end then), or an error.
	Authenticate(ctx context.Context, token string) (id Identity, expires time.Time, err error)

	// Refresh exchanges a refresh token for a new Session, where supported.
	// An SSO-backed provider returns ErrUnsupported.
	Refresh(ctx context.Context, refreshToken string) (Session, error)
}
