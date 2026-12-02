package notify

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cragone/Super-Argus/internal/models"
	"github.com/stretchr/testify/require"
)

func sendGridChannel(t *testing.T, s *Sealer, to ...string) models.NotificationChannel {
	cfg := SendGridConfig{AccountSID: "AC123", From: "alerts@argus.local", FromName: "Argus", To: to}
	enc, err := s.Seal("the-auth-token")
	require.NoError(t, err)
	cfg.AuthTokenEnc = enc
	b, _ := json.Marshal(cfg)
	return models.NotificationChannel{Name: "c", Type: "sendgrid", Config: string(b)}
}

func TestSendGridSendsOneRequestForAllRecipients(t *testing.T) {
	var gotUser, gotPass, gotPath string
	var calls int
	var msg sendGridMessage
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		gotUser, gotPass, _ = r.BasicAuth()
		gotPath = r.URL.Path
		require.NoError(t, json.NewDecoder(r.Body).Decode(&msg))
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	s := NewSealer("k")
	sg := &SendGrid{Sealer: s, Sleep: func(time.Duration) {}, BaseURL: srv.URL}
	ch := sendGridChannel(t, s, "oncall@example.com", "lead@example.com")
	require.NoError(t, sg.Send(t.Context(), ch, Payload{Status: "firing", RuleName: "disk-full"}))
	require.Equal(t, 1, calls, "one request covers every recipient")
	require.Equal(t, "/v1/Emails", gotPath)
	require.Equal(t, "AC123", gotUser, "Account SID is the basic-auth user")
	require.Equal(t, "the-auth-token", gotPass, "auth token is the basic-auth password")
	require.Equal(t, sendGridAddress{Address: "alerts@argus.local", Name: "Argus"}, msg.From)
	require.ElementsMatch(t, []sendGridAddress{{Address: "oncall@example.com"}, {Address: "lead@example.com"}}, msg.To)
	require.Equal(t, "[Argus] FIRING: disk-full", msg.Content.Subject)
	require.Contains(t, msg.Content.HTML, "Rule: disk-full")
}

func TestSendGridRetriesThenGivesUp(t *testing.T) {
	calls, status := 0, http.StatusServiceUnavailable
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(status)
	}))
	defer srv.Close()

	s := NewSealer("k")
	var sleeps []time.Duration
	sg := &SendGrid{Sealer: s, Sleep: func(d time.Duration) { sleeps = append(sleeps, d) }, BaseURL: srv.URL}
	ch := sendGridChannel(t, s, "oncall@example.com")
	require.Error(t, sg.Send(t.Context(), ch, Payload{}))
	require.Equal(t, 3, calls, "retried through all attempts")
	require.Equal(t, []time.Duration{time.Second, 2 * time.Second}, sleeps)

	calls, status = 0, http.StatusBadRequest
	require.Error(t, sg.Send(t.Context(), ch, Payload{}))
	require.Equal(t, 1, calls, "4xx is not retried")
}

func TestSendGridHTMLEscapesLogLines(t *testing.T) {
	h := sendGridHTML("panic: <script>alert(1)</script> & more\nsecond line")
	require.NotContains(t, h, "<script>")
	require.Contains(t, h, "&lt;script&gt;")
	require.Contains(t, h, "&amp; more\nsecond line")
}

func TestSendGridNeedsAccountSID(t *testing.T) {
	s := NewSealer("k")
	ch := sendGridChannel(t, s, "oncall@example.com")
	var cfg SendGridConfig
	require.NoError(t, json.Unmarshal([]byte(ch.Config), &cfg))
	cfg.AccountSID = ""
	b, _ := json.Marshal(cfg)
	ch.Config = string(b)
	require.Error(t, (&SendGrid{Sealer: s}).Send(t.Context(), ch, Payload{}))
}

func TestSendGridBodyIncludesServiceLevelAndLogs(t *testing.T) {
	p := Payload{
		Status: "firing", RuleName: "api errors", At: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		Service: "api", Level: "error and above", Window: "5m",
		Logs: []LogLine{{At: time.Date(2026, 1, 2, 3, 4, 1, 0, time.UTC), Line: "first"}},
	}
	body := sendGridBody(p)
	require.Contains(t, body, "Service: api\n")
	require.Contains(t, body, "Level: error and above\n")
	require.Contains(t, body, "Window: 5m\n")
	require.Contains(t, body, "Log lines (1, oldest first):\n")
	require.Contains(t, body, "03:04:01.000  first\n")

	plain := sendGridBody(Payload{Status: "firing", RuleName: "r", At: p.At})
	require.NotContains(t, plain, "Service:")
	require.NotContains(t, plain, "Log lines")
}
