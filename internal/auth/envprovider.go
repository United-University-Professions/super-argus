package auth

import (
	"context"
	"errors"
	"time"

	"github.com/cragone/Super-Argus/internal/models"
	"gorm.io/gorm"
)

// ErrInvalidCredentials means the email/password pair (or, for an SSO
// provider, the session) does not identify a usable account.
var ErrInvalidCredentials = errors.New("invalid credentials")

// dummyHash equalizes the time VerifyPassword takes for an unknown email, so
// a login attempt can't be used to enumerate accounts by timing.
var dummyHash, _ = HashPassword("argus-dummy-password")

// EnvProvider is the default Provider: a local users table, argon2id
// passwords, and self-issued JWT sessions. It is what Argus uses when no
// other provider is configured (ARGUS_AUTH_PROVIDER unset or "env").
type EnvProvider struct {
	DB     *gorm.DB
	Tokens *TokenManager
}

// NewEnvProvider returns a Provider backed by db and tokens.
func NewEnvProvider(db *gorm.DB, tokens *TokenManager) *EnvProvider {
	return &EnvProvider{DB: db, Tokens: tokens}
}

func (p *EnvProvider) session(u *models.User) (Session, error) {
	acc, ref, err := p.Tokens.IssuePair(u.ID, u.Role)
	if err != nil {
		return Session{}, err
	}
	return Session{
		Identity:     Identity{UserID: u.ID, Email: u.Email, Role: u.Role},
		AccessToken:  acc,
		AccessTTL:    p.Tokens.AccessTTL,
		RefreshToken: ref,
		RefreshTTL:   p.Tokens.RefreshTTL,
	}, nil
}

// Login verifies email/password against the local users table.
func (p *EnvProvider) Login(_ context.Context, email, password string) (Session, error) {
	var u models.User
	err := p.DB.Where("email = ?", email).First(&u).Error
	if err != nil {
		VerifyPassword(password, dummyHash)
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return Session{}, err
		}
		return Session{}, ErrInvalidCredentials
	}
	if !VerifyPassword(password, u.PasswordHash) {
		return Session{}, ErrInvalidCredentials
	}
	return p.session(&u)
}

// Authenticate parses a locally-issued access token, then re-reads the user
// so a role change (or deletion) takes effect on the very next request
// instead of waiting for the token to expire or be refreshed; it also gives
// the caller the user's current email, same as before, for /me.
func (p *EnvProvider) Authenticate(_ context.Context, token string) (Identity, time.Time, error) {
	c, err := p.Tokens.Parse(token, TypeAccess)
	if err != nil {
		return Identity{}, time.Time{}, err
	}
	var u models.User
	if err := p.DB.First(&u, "id = ?", c.Subject).Error; err != nil {
		return Identity{}, time.Time{}, ErrInvalidCredentials
	}
	if models.RoleRank(u.Role) == 0 {
		return Identity{}, time.Time{}, ErrInvalidCredentials
	}
	return Identity{UserID: u.ID, Email: u.Email, Role: u.Role}, c.ExpiresAt.Time, nil
}

// Refresh verifies a refresh token and re-looks-up the user (so a deleted or
// demoted user cannot refresh into a still-valid session).
func (p *EnvProvider) Refresh(_ context.Context, refreshToken string) (Session, error) {
	c, err := p.Tokens.Parse(refreshToken, TypeRefresh)
	if err != nil {
		return Session{}, ErrInvalidCredentials
	}
	var u models.User
	if err := p.DB.First(&u, "id = ?", c.Subject).Error; err != nil {
		return Session{}, ErrInvalidCredentials
	}
	return p.session(&u)
}
