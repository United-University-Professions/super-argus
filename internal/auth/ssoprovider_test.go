package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cragone/Super-Argus/internal/models"
	"github.com/stretchr/testify/require"
)

// fakeAuth stands in for uup-auth's check_session endpoint.
func fakeAuth(t *testing.T, system string, handle func(w http.ResponseWriter, token string)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/auth/check_session", r.URL.Path)
		require.Equal(t, system, r.URL.Query().Get("system"))
		h := r.Header.Get("Authorization")
		tok, ok := strings.CutPrefix(h, "Bearer ")
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		handle(w, tok)
	}))
}

func TestSSOProviderAuthenticate(t *testing.T) {
	srv := fakeAuth(t, "argus", func(w http.ResponseWriter, token string) {
		switch token {
		case "admin-tok":
			_ = json.NewEncoder(w).Encode(checkSessionResponse{Email: "a@x.io", IsAdmin: true})
		case "editor-tok":
			_ = json.NewEncoder(w).Encode(checkSessionResponse{Email: "e@x.io", Roles: []string{"viewer", "editor"}})
		case "viewer-tok":
			_ = json.NewEncoder(w).Encode(checkSessionResponse{Email: "v@x.io", Roles: []string{"viewer"}})
		case "no-role-tok":
			_ = json.NewEncoder(w).Encode(checkSessionResponse{Email: "n@x.io", Roles: []string{"some-other-role"}})
		case "no-access-tok":
			w.WriteHeader(http.StatusForbidden)
		case "server-error-tok":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	})
	defer srv.Close()

	p := NewSSOProvider(srv.URL)

	id, expires, err := p.Authenticate(context.Background(), "admin-tok")
	require.NoError(t, err)
	require.Equal(t, Identity{UserID: "a@x.io", Email: "a@x.io", Role: models.RoleAdmin}, id)
	require.True(t, expires.IsZero())

	id, _, err = p.Authenticate(context.Background(), "editor-tok")
	require.NoError(t, err)
	require.Equal(t, models.RoleEditor, id.Role)

	id, _, err = p.Authenticate(context.Background(), "viewer-tok")
	require.NoError(t, err)
	require.Equal(t, models.RoleViewer, id.Role)

	_, _, err = p.Authenticate(context.Background(), "no-role-tok")
	require.ErrorIs(t, err, ErrInvalidCredentials)

	_, _, err = p.Authenticate(context.Background(), "no-access-tok")
	require.ErrorIs(t, err, ErrInvalidCredentials)

	_, _, err = p.Authenticate(context.Background(), "bogus-tok")
	require.Error(t, err)
	require.False(t, errors.Is(err, ErrInvalidCredentials), "a 401 from uup-auth is an error, not a role decision")

	_, _, err = p.Authenticate(context.Background(), "server-error-tok")
	require.Error(t, err)
}

func TestSSOProviderLoginAndRefreshUnsupported(t *testing.T) {
	p := NewSSOProvider("http://unused.invalid")
	_, err := p.Login(context.Background(), "a@x.io", "pw")
	require.ErrorIs(t, err, ErrUnsupported)
	_, err = p.Refresh(context.Background(), "whatever")
	require.ErrorIs(t, err, ErrUnsupported)
}
