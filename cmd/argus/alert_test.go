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

type fakeAlertServer struct {
	rules    []alertRuleView
	channels []channelView
	events   []alertEventView
	created  []map[string]any
	updated  map[string]map[string]any // id -> posted body
	deleted  []string
}

func (f *fakeAlertServer) client(t *testing.T, stdin string) (*alertClient, *bytes.Buffer) {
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
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/alert-rules":
			_ = json.NewEncoder(w).Encode(f.rules)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/alert-rules/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/alert-rules/")
			for _, rule := range f.rules {
				if rule.ID == id {
					_ = json.NewEncoder(w).Encode(rule)
					return
				}
			}
			http.NotFound(w, r)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/alert-rules":
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			f.created = append(f.created, in)
			name, _ := in["name"].(string)
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(alertRuleView{ID: "new1", Name: name})
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/v1/alert-rules/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/alert-rules/")
			var in map[string]any
			_ = json.NewDecoder(r.Body).Decode(&in)
			if f.updated == nil {
				f.updated = map[string]map[string]any{}
			}
			f.updated[id] = in
			name, _ := in["name"].(string)
			_ = json.NewEncoder(w).Encode(alertRuleView{ID: id, Name: name})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/api/v1/alert-rules/"):
			f.deleted = append(f.deleted, strings.TrimPrefix(r.URL.Path, "/api/v1/alert-rules/"))
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/alert-events":
			_ = json.NewEncoder(w).Encode(f.events)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	out := &bytes.Buffer{}
	c := &alertClient{base: srv.URL, http: srv.Client(), in: strings.NewReader(stdin), out: out}
	require.NoError(t, c.login(context.Background(), "a@x.io", "pw"))
	return c, out
}

func TestAlertList(t *testing.T) {
	f := &fakeAlertServer{rules: []alertRuleView{
		{ID: "r1", Name: "high-error-rate", Enabled: true, Services: []string{"api"}, Level: "error",
			State: alertStateView{State: "firing"}, Window: "5m"},
		{ID: "r2", Name: "raw-query", Enabled: false, Query: "count_over_time({service=\"x\"}[5m])",
			Comparator: "gt", State: alertStateView{State: "ok"}, Window: "5m"},
	}}
	c, out := f.client(t, "")
	rules, err := c.list(context.Background())
	require.NoError(t, err)
	printRuleTable(out, rules)
	require.Contains(t, out.String(), "high-error-rate")
	require.Contains(t, out.String(), "disabled")
	require.Contains(t, out.String(), "firing")
}

func TestAlertListEmpty(t *testing.T) {
	f := &fakeAlertServer{}
	c, out := f.client(t, "")
	rules, err := c.list(context.Background())
	require.NoError(t, err)
	printRuleTable(out, rules)
	require.Contains(t, out.String(), "no alert rules")
}

func TestAlertGet(t *testing.T) {
	f := &fakeAlertServer{rules: []alertRuleView{{ID: "r1", Name: "n", Services: []string{"api"}, Level: "warn"}}}
	c, out := f.client(t, "")
	rule, err := c.get(context.Background(), "r1")
	require.NoError(t, err)
	printRuleDetail(out, rule)
	require.Contains(t, out.String(), "services:   api")
	require.Contains(t, out.String(), "level:      warn")
}

func TestAlertCreate(t *testing.T) {
	f := &fakeAlertServer{}
	c, _ := f.client(t, "")
	enabled := true
	in := alertRuleInput{Name: "r", Services: []string{"api"}, Level: "error", Enabled: &enabled,
		NotifyChannelIDs: []string{"c1"}}
	rule, err := c.create(context.Background(), in)
	require.NoError(t, err)
	require.Equal(t, "r", rule.Name)
	require.Len(t, f.created, 1)
	require.Equal(t, []any{"api"}, f.created[0]["services"])
	require.Equal(t, "error", f.created[0]["level"])
}

func TestAlertDeleteAsksForConfirmation(t *testing.T) {
	f := &fakeAlertServer{}
	c, out := f.client(t, "y\n")
	require.NoError(t, c.delete(context.Background(), "r1", false))
	require.Equal(t, []string{"r1"}, f.deleted)
	require.Contains(t, out.String(), "Delete alert rule r1? [y/N]")
}

func TestAlertDeleteDeclinedSendsNothing(t *testing.T) {
	f := &fakeAlertServer{}
	c, _ := f.client(t, "n\n")
	require.EqualError(t, c.delete(context.Background(), "r1", false), "aborted")
	require.Empty(t, f.deleted)
}

func TestAlertEvents(t *testing.T) {
	f := &fakeAlertServer{events: []alertEventView{{RuleName: "r", State: "firing", Value: 12, At: "2026-01-01T00:00:00Z", Notified: true}}}
	c, out := f.client(t, "")
	evs, err := c.events(context.Background(), "", 0)
	require.NoError(t, err)
	printEventTable(out, evs)
	require.Contains(t, out.String(), "firing")
}

func TestAlertResolveChannelsByIDAndName(t *testing.T) {
	f := &fakeAlertServer{channels: []channelView{{ID: "c1", Name: "oncall-slack"}, {ID: "c2", Name: "oncall-sms"}}}
	c, _ := f.client(t, "")
	ids, err := c.resolveChannels(context.Background(), []string{"oncall-slack", "c2", "ONCALL-SLACK"})
	require.NoError(t, err)
	require.Equal(t, []string{"c1", "c2", "c1"}, ids)
}

func TestAlertResolveChannelsUnknown(t *testing.T) {
	f := &fakeAlertServer{channels: []channelView{{ID: "c1", Name: "oncall-slack"}}}
	c, _ := f.client(t, "")
	_, err := c.resolveChannels(context.Background(), []string{"ghost"})
	require.ErrorContains(t, err, `unknown channel: "ghost"`)
}

func TestAlertResolveChannelsEmptyIsNoOp(t *testing.T) {
	f := &fakeAlertServer{}
	c, _ := f.client(t, "")
	ids, err := c.resolveChannels(context.Background(), nil)
	require.NoError(t, err)
	require.Empty(t, ids)
}

// --- alertFlags merge behavior ---

func parseAlertFlags(t *testing.T, enabledDefault bool, args ...string) *alertFlags {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	af := newAlertFlags(fs, enabledDefault)
	require.NoError(t, fs.Parse(args))
	return af
}

func TestAlertFlagsApplyVisitedOnlyChangesGivenFields(t *testing.T) {
	enabled := true
	cur := alertRuleInput{
		Name: "kept", Query: "count_over_time({service=\"api\"}[5m])", Comparator: "gt", Threshold: 1,
		Window: "5m", ForDuration: "1m", Cooldown: "10m", Enabled: &enabled, NotifyChannelIDs: []string{"c1"},
	}
	af := parseAlertFlags(t, true, "-enabled=false")
	af.applyVisited(&cur)
	require.False(t, *cur.Enabled)
	require.Equal(t, "count_over_time({service=\"api\"}[5m])", cur.Query)
	require.Equal(t, "gt", cur.Comparator)
	require.Equal(t, 1.0, cur.Threshold)
	require.Equal(t, "5m", cur.Window)
}

func TestAlertFlagsApplyVisitedQueryAloneClearsServices(t *testing.T) {
	cur := alertRuleInput{Services: []string{"api"}, Level: "error"}
	af := parseAlertFlags(t, true, "-query", "count_over_time({service=\"x\"}[5m])")
	af.applyVisited(&cur)
	require.Nil(t, cur.Services)
	require.Equal(t, "count_over_time({service=\"x\"}[5m])", cur.Query)
}

func TestAlertFlagsApplyVisitedQueryAndServicesKeepsServices(t *testing.T) {
	cur := alertRuleInput{}
	af := parseAlertFlags(t, true, "-query", "ignored", "-services", "api,worker")
	af.applyVisited(&cur)
	require.Equal(t, []string{"api", "worker"}, cur.Services)
}

func TestAlertFlagsApplySetsEveryField(t *testing.T) {
	af := parseAlertFlags(t, true, "-services", "api", "-level", "warn", "-window", "1m")
	var in alertRuleInput
	af.apply(&in)
	require.Equal(t, []string{"api"}, in.Services)
	require.Equal(t, "warn", in.Level)
	require.Equal(t, "1m", in.Window)
	require.True(t, *in.Enabled)
}

func TestAlertClientUsesAPIKeyInsteadOfLogin(t *testing.T) {
	var gotKey string
	loginCalled := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/auth/login" {
			loginCalled = true
			http.Error(w, "should not be called", http.StatusInternalServerError)
			return
		}
		gotKey = r.Header.Get("X-Argus-Key")
		_ = json.NewEncoder(w).Encode([]alertRuleView{})
	}))
	t.Cleanup(srv.Close)
	c := &alertClient{base: srv.URL, http: srv.Client(), apiKey: "argus_test_key"}
	require.NoError(t, c.login(context.Background(), "ignored@x.io", "ignored"))
	require.False(t, loginCalled)
	_, err := c.list(context.Background())
	require.NoError(t, err)
	require.Equal(t, "argus_test_key", gotKey)
}
