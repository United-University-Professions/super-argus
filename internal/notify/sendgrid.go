package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"strings"
	"time"

	"github.com/cragone/Super-Argus/internal/models"
)

// SendGridConfig is the JSON stored in NotificationChannel.Config for type
// "sendgrid". Like the UUP services' mailer, it signs in to Twilio's Email API
// with the Twilio Account SID and Auth Token (AuthTokenEnc is the
// Sealer-encrypted token).
type SendGridConfig struct {
	AccountSID   string   `json:"account_sid"`
	AuthTokenEnc string   `json:"auth_token_enc,omitempty"`
	From         string   `json:"from"`
	FromName     string   `json:"from_name,omitempty"`
	To           []string `json:"to"`
}

// SendGrid delivers payloads as email through Twilio's Email API
// (POST https://comms.twilio.com/v1/Emails, HTTP Basic auth with the Account
// SID and Auth Token), one request addressed to every recipient. 5xx, 429 and
// network errors are retried; other 4xx responses fail immediately, same
// policy as Webhook and SMS.
type SendGrid struct {
	Client   *http.Client
	Sealer   *Sealer
	Attempts int                 // default 3
	Backoff  time.Duration       // first delay, doubled each retry; default 1s
	Sleep    func(time.Duration) // injectable for tests
	BaseURL  string              // injectable for tests; defaults to the real Twilio Email API
}

const sendGridBaseURL = "https://comms.twilio.com"

type sendGridAddress struct {
	Address string `json:"address"`
	Name    string `json:"name,omitempty"`
}

type sendGridContent struct {
	Subject string `json:"subject"`
	HTML    string `json:"html"`
}

type sendGridMessage struct {
	From    sendGridAddress   `json:"from"`
	To      []sendGridAddress `json:"to"`
	Content sendGridContent   `json:"content"`
}

// Send implements Notifier.
func (g *SendGrid) Send(ctx context.Context, ch models.NotificationChannel, p Payload) error {
	var cfg SendGridConfig
	if err := json.Unmarshal([]byte(ch.Config), &cfg); err != nil || cfg.AccountSID == "" || cfg.From == "" || len(cfg.To) == 0 {
		return errors.New("channel has no valid sendgrid config")
	}
	var authToken string
	if cfg.AuthTokenEnc != "" && g.Sealer != nil {
		k, err := g.Sealer.Open(cfg.AuthTokenEnc)
		if err != nil {
			return errors.New("cannot decrypt channel secret")
		}
		authToken = k
	}

	to := make([]sendGridAddress, len(cfg.To))
	for i, addr := range cfg.To {
		to[i] = sendGridAddress{Address: addr}
	}
	msg := sendGridMessage{
		From: sendGridAddress{Address: cfg.From, Name: cfg.FromName},
		To:   to,
		Content: sendGridContent{
			Subject: fmt.Sprintf("[Argus] %s: %s", strings.ToUpper(p.Status), p.RuleName),
			HTML:    sendGridHTML(sendGridBody(p)),
		},
	}
	body, err := json.Marshal(msg)
	if err != nil {
		return err
	}

	base := g.BaseURL
	if base == "" {
		base = sendGridBaseURL
	}
	target := base + "/v1/Emails"

	attempts, backoff, sleep := g.Attempts, g.Backoff, g.Sleep
	if attempts <= 0 {
		attempts = 3
	}
	if backoff <= 0 {
		backoff = time.Second
	}
	if sleep == nil {
		sleep = time.Sleep
	}
	client := g.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}

	var lastErr error
	for i := 0; i < attempts; i++ {
		if i > 0 {
			sleep(backoff << (i - 1))
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}
		retry, err := g.post(ctx, client, target, cfg.AccountSID, authToken, body)
		if err == nil {
			return nil
		}
		lastErr = err
		if !retry {
			break
		}
	}
	return lastErr
}

func (g *SendGrid) post(ctx context.Context, c *http.Client, target, accountSID, authToken string, body []byte) (retry bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(accountSID, authToken)
	resp, err := c.Do(req)
	if err != nil {
		return true, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode/100 == 2:
		return false, nil
	case resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests:
		return true, fmt.Errorf("twilio email returned %d", resp.StatusCode)
	default:
		return false, fmt.Errorf("twilio email returned %d", resp.StatusCode)
	}
}

// sendGridHTML wraps the plain-text body for the API's html field, keeping its
// line breaks and column alignment and escaping anything a log line contains.
func sendGridHTML(text string) string {
	return `<pre style="font-family:Menlo,Consolas,monospace;font-size:13px;white-space:pre-wrap">` + html.EscapeString(text) + `</pre>`
}

func sendGridBody(p Payload) string {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "Rule: %s\n", p.RuleName)
	fmt.Fprintf(&buf, "Status: %s\n", p.Status)
	fmt.Fprintf(&buf, "Query: %s\n", p.Query)
	fmt.Fprintf(&buf, "Comparator: %s\n", p.Comparator)
	fmt.Fprintf(&buf, "Threshold: %v\n", p.Threshold)
	fmt.Fprintf(&buf, "Value: %v\n", p.Value)
	fmt.Fprintf(&buf, "At: %s\n", p.At.Format(time.RFC3339))
	if p.Service != "" {
		fmt.Fprintf(&buf, "Service: %s\n", p.Service)
	}
	if p.Level != "" {
		fmt.Fprintf(&buf, "Level: %s\n", p.Level)
	}
	if p.Window != "" {
		fmt.Fprintf(&buf, "Window: %s\n", p.Window)
	}
	if len(p.Logs) > 0 {
		fmt.Fprintf(&buf, "\nLog lines (%d, oldest first):\n", len(p.Logs))
		for _, l := range p.Logs {
			fmt.Fprintf(&buf, "%s  %s\n", l.At.UTC().Format("15:04:05.000"), oneLine(l.Line))
		}
	}
	return buf.String()
}
