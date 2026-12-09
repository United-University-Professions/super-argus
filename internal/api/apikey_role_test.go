package api

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"

	"testing"

	"github.com/cragone/Super-Argus/internal/auth"
	"github.com/cragone/Super-Argus/internal/ingest"
	"github.com/cragone/Super-Argus/internal/models"
	"github.com/cragone/Super-Argus/internal/notify"
	"github.com/stretchr/testify/require"
)

// apiKey creates an API key with the given role (""/viewer/editor) directly
// in the DB and returns its plaintext value.
func (e *env) apiKey(role string) string {
	key, prefix, hash, err := auth.GenerateAPIKey()
	require.NoError(e.t, err)
	k := models.APIKey{Name: "test-" + role + "-key", KeyHash: hash, KeyPrefix: prefix, Role: role}
	require.NoError(e.t, e.srv.DB.Create(&k).Error)
	return key
}

// doKey is like do, but authenticates with X-Argus-Key instead of a bearer token.
func (e *env) doKey(method, path, key string, body any) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		require.NoError(e.t, json.NewEncoder(&buf).Encode(body))
	}
	req := httptest.NewRequest(method, path, &buf)
	if key != "" {
		req.Header.Set(ingest.KeyHeader, key)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func TestAPIKeyRoleBlankIsIngestOnly(t *testing.T) {
	e := newEnv(t)
	key := e.apiKey("")
	require.Equal(t, 401, e.doKey("GET", "/api/v1/alert-rules", key, nil).Code)
	require.Equal(t, 401, e.doKey("GET", "/api/v1/channels", key, nil).Code)
	require.Equal(t, 401, e.doKey("GET", "/api/v1/me", key, nil).Code)
}

func TestAPIKeyRoleUnknownOrRevokedKey(t *testing.T) {
	e := newEnv(t)
	require.Equal(t, 401, e.doKey("GET", "/api/v1/alert-rules", "argus_bogus", nil).Code)
}

func TestAPIKeyRoleViewerReadsButCannotWrite(t *testing.T) {
	e := newEnv(t)
	key := e.apiKey(models.RoleViewer)
	require.Equal(t, 200, e.doKey("GET", "/api/v1/alert-rules", key, nil).Code)
	// Listing channels is itself editor-gated, like alert-rule writes -- a
	// viewer-role key can read alert rules/events but nothing about channels.
	require.Equal(t, 403, e.doKey("GET", "/api/v1/channels", key, nil).Code)
	require.Equal(t, 403, e.doKey("POST", "/api/v1/alert-rules", key, map[string]any{
		"name": "r", "services": []string{"api"}, "level": "error",
	}).Code)
	require.Equal(t, 403, e.doKey("POST", "/api/v1/channels", key, map[string]any{
		"name": "c", "type": "email", "smtp_host": "smtp.x.io", "smtp_port": 587, "from": "a@x.io", "to": []string{"b@x.io"},
	}).Code)
}

func TestAPIKeyRoleEditorManagesAlertRulesAndChannels(t *testing.T) {
	e := newEnv(t)
	e.srv.Sealer = notify.NewSealer("test-secret")
	key := e.apiKey(models.RoleEditor)

	rec := e.doKey("POST", "/api/v1/alert-rules", key, map[string]any{
		"name": "high-error-rate", "services": []string{"api"}, "level": "error",
	})
	require.Equal(t, 201, rec.Code, rec.Body.String())

	rec = e.doKey("POST", "/api/v1/channels", key, map[string]any{
		"name": "ops-email", "type": "email", "smtp_host": "smtp.x.io", "smtp_port": 587,
		"from": "a@x.io", "to": []string{"b@x.io"}, "secret": "hunter2",
	})
	require.Equal(t, 201, rec.Code, rec.Body.String())
	ch := decodeBody[channelView](t, rec.Body.Bytes())

	require.Equal(t, 200, e.doKey("PUT", "/api/v1/channels/"+ch.ID, key, map[string]any{
		"name": "ops-email", "type": "email", "smtp_host": "smtp.x.io", "smtp_port": 587,
		"from": "a@x.io", "to": []string{"b@x.io"},
	}).Code)
	require.Equal(t, 204, e.doKey("DELETE", "/api/v1/channels/"+ch.ID, key, nil).Code)
}

func TestAPIKeyRoleEditorCannotReachAdminRoutes(t *testing.T) {
	e := newEnv(t)
	key := e.apiKey(models.RoleEditor)
	require.Equal(t, 403, e.doKey("GET", "/api/v1/api-keys", key, nil).Code)
	require.Equal(t, 403, e.doKey("POST", "/api/v1/api-keys", key, map[string]any{"name": "x"}).Code)
	require.Equal(t, 403, e.doKey("POST", "/api/v1/services/web/restart", key, nil).Code)
	require.Equal(t, 403, e.doKey("GET", "/api/v1/actions", key, nil).Code)
}

func TestCreateAPIKeyRejectsAdminRole(t *testing.T) {
	e := newEnv(t)
	admin, _, _ := e.login("admin@x.io", "adminpw")
	require.Equal(t, 400, e.do("POST", "/api/v1/api-keys", admin, map[string]any{"name": "x", "role": "admin"}).Code)

	rec := e.do("POST", "/api/v1/api-keys", admin, map[string]any{"name": "ok", "role": "editor"})
	require.Equal(t, 201, rec.Code, rec.Body.String())
	created := decodeBody[apiKeyView](t, rec.Body.Bytes())
	require.Equal(t, "editor", created.Role)
}
