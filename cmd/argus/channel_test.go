package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type fakeChannelServer struct {
	channels []channelView
	created  []map[string]any
	updated  map[string]map[string]any // id -> posted body
	deleted  []string
	tested   []string
	testOK   bool
	testErr  string
}

func (f *fakeChannelServer) client(t *testing.T, stdin string) (*channelClient, *bytes.Buffer) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/auth/login" && r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, `{"error":{"code":"unauthorized","message":"no token"}}`, http.StatusUnauthorized)
			return
		}
		switch {
		case r.URL.Path == "/api/v1/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "tok"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/channels":
			_ = json.NewEncoder(w).Encode(f.channels)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/channels":
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			f.created = append(f.created, in)
			w.WriteHeader(http.StatusCreated)
			name, _ := in["name"].(string)
			typ, _ := in["type"].(string)
			_ = json.NewEncoder(w).Encode(channelView{ID: "new1", Name: name, Type: typ})
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/v1/channels/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/channels/")
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			if f.updated == nil {
				f.updated = map[string]map[string]any{}
			}
			f.updated[id] = in
			name, _ := in["name"].(string)
			typ, _ := in["type"].(string)
			_ = json.NewEncoder(w).Encode(channelView{ID: id, Name: name, Type: typ})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/channels/"):
			f.deleted = append(f.deleted, strings.TrimPrefix(r.URL.Path, "/api/v1/channels/"))
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/test"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/channels/"), "/test")
			f.tested = append(f.tested, id)
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": f.testOK, "error": f.testErr})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	out := &bytes.Buffer{}
	c := &channelClient{base: srv.URL, http: srv.Client(), in: strings.NewReader(stdin), out: out}
	require.NoError(t, c.login(context.Background(), "a@x.io", "pw"))
	return c, out
}

func TestChannelList(t *testing.T) {
	f := &fakeChannelServer{channels: []channelView{
		{ID: "c1", Name: "oncall-webhook", Type: "webhook", URLHost: "hooks.example.com", HasSecret: true},
		{ID: "c2", Name: "oncall-sendgrid", Type: "sendgrid", From: "a@x.io", To: []string{"b@x.io"}},
	}}
	c, out := f.client(t, "")
	cs, err := c.list(context.Background())
	require.NoError(t, err)
	printChannelTable(out, cs)
	require.Contains(t, out.String(), "oncall-webhook")
	require.Contains(t, out.String(), "has secret")
	require.Contains(t, out.String(), "no secret")
}

func TestChannelListEmpty(t *testing.T) {
	f := &fakeChannelServer{}
	c, out := f.client(t, "")
	cs, err := c.list(context.Background())
	require.NoError(t, err)
	printChannelTable(out, cs)
	require.Contains(t, out.String(), "no notification channels")
}

func TestChannelFind(t *testing.T) {
	f := &fakeChannelServer{channels: []channelView{{ID: "c1", Name: "a"}, {ID: "c2", Name: "b"}}}
	c, _ := f.client(t, "")
	ch, err := c.find(context.Background(), "c2")
	require.NoError(t, err)
	require.Equal(t, "b", ch.Name)
	_, err = c.find(context.Background(), "ghost")
	require.ErrorContains(t, err, "no such channel")
}

func TestChannelCreate(t *testing.T) {
	f := &fakeChannelServer{}
	c, _ := f.client(t, "")
	in := channelInput{Name: "webhook-1", Type: "webhook", URL: "https://example.com/hook"}
	secret := "shh"
	in.Secret = &secret
	view, err := c.create(context.Background(), in)
	require.NoError(t, err)
	require.Equal(t, "webhook-1", view.Name)
	require.Equal(t, []map[string]any{{"name": "webhook-1", "type": "webhook", "url": "https://example.com/hook",
		"smtp_host": "", "smtp_port": float64(0), "username": "", "account_sid": "", "from": "", "to": nil,
		"secret": "shh"}}, f.created)
}

func TestChannelDeleteAsksForConfirmation(t *testing.T) {
	f := &fakeChannelServer{}
	c, out := f.client(t, "y\n")
	require.NoError(t, c.delete(context.Background(), "c1", false))
	require.Equal(t, []string{"c1"}, f.deleted)
	require.Contains(t, out.String(), "Delete channel c1? [y/N]")
}

func TestChannelDeleteDeclinedSendsNothing(t *testing.T) {
	f := &fakeChannelServer{}
	c, _ := f.client(t, "n\n")
	require.EqualError(t, c.delete(context.Background(), "c1", false), "aborted")
	require.Empty(t, f.deleted)
}

func TestChannelDeleteYesSkipsPrompt(t *testing.T) {
	f := &fakeChannelServer{}
	c, out := f.client(t, "")
	require.NoError(t, c.delete(context.Background(), "c1", true))
	require.NotContains(t, out.String(), "[y/N]")
}

func TestChannelTest(t *testing.T) {
	f := &fakeChannelServer{testOK: true}
	c, _ := f.client(t, "")
	require.NoError(t, c.test(context.Background(), "c1"))
	require.Equal(t, []string{"c1"}, f.tested)
}

func TestChannelTestReportsFailure(t *testing.T) {
	f := &fakeChannelServer{testOK: false, testErr: "smtp: connection refused"}
	c, _ := f.client(t, "")
	require.EqualError(t, c.test(context.Background(), "c1"), "smtp: connection refused")
}

// --- channelFlags merge behavior ---

func parseChannelFlags(t *testing.T, args ...string) *channelFlags {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	cf := newChannelFlags(fs)
	require.NoError(t, fs.Parse(args))
	return cf
}

func TestChannelFlagsApplyVisitedOnlyChangesGivenFields(t *testing.T) {
	cf := parseChannelFlags(t, "-from", "new@x.io")
	in := channelInput{Name: "kept", Type: "email", SMTPHost: "smtp.old.com", SMTPPort: 587, From: "old@x.io",
		To: []string{"a@x.io"}}
	cf.applyVisited(&in)
	require.Equal(t, channelInput{Name: "kept", Type: "email", SMTPHost: "smtp.old.com", SMTPPort: 587,
		From: "new@x.io", To: []string{"a@x.io"}}, in)
}

func TestChannelFlagsApplyAllSetsEveryField(t *testing.T) {
	cf := parseChannelFlags(t, "-webhook-url", "https://x", "-to", "a@x.io, b@x.io")
	in := channelInput{Name: "n", Type: "webhook"}
	cf.applyAll(&in)
	require.Equal(t, "https://x", in.URL)
	require.Equal(t, []string{"a@x.io", "b@x.io"}, in.To)
}

func TestChannelFlagsApplySecretStdinConvention(t *testing.T) {
	cf := parseChannelFlags(t, "-secret", "-")
	in := channelInput{}
	require.NoError(t, cf.applySecret(&in, strings.NewReader("sekret\n")))
	require.Equal(t, "sekret", *in.Secret)
}

func TestChannelFlagsApplySecretClear(t *testing.T) {
	cf := parseChannelFlags(t, "-clear-secret")
	in := channelInput{}
	require.NoError(t, cf.applySecret(&in, strings.NewReader("")))
	require.Equal(t, "", *in.Secret)
}

func TestChannelClientUsesAPIKeyInsteadOfLogin(t *testing.T) {
	var gotKey string
	loginCalled := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/auth/login" {
			loginCalled = true
			http.Error(w, "should not be called", http.StatusInternalServerError)
			return
		}
		gotKey = r.Header.Get("X-Argus-Key")
		_ = json.NewEncoder(w).Encode([]channelView{})
	}))
	t.Cleanup(srv.Close)
	c := &channelClient{base: srv.URL, http: srv.Client(), apiKey: "argus_test_key"}
	require.NoError(t, c.login(context.Background(), "ignored@x.io", "ignored"))
	require.False(t, loginCalled)
	_, err := c.list(context.Background())
	require.NoError(t, err)
	require.Equal(t, "argus_test_key", gotKey)
}

func TestSplitCSV(t *testing.T) {
	require.Nil(t, splitCSV(""))
	require.Nil(t, splitCSV("  "))
	require.Equal(t, []string{"a", "b"}, splitCSV("a, b"))
}
