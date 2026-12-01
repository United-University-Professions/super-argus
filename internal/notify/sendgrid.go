package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/cragone/Super-Argus/internal/models"
)

// SendGridConfig is the JSON stored in NotificationChannel.Config for type
// "sendgrid". APIKeyEnc is the Sealer-encrypted SendGrid API key.
type SendGridConfig struct {
	APIKeyEnc string   `json:"api_key_enc,omitempty"`
	From      string   `json:"from"`
	To        []string `json:"to"`
}

// SendGrid delivers payloads as email via SendGrid's Mail Send REST API
// (https://docs.sendgrid.com/api-reference/mail-send/mail-send), one request
// addressed to every recipient. 5xx, 429 and network errors are retried;
// other 4xx responses fail immediately, same policy as Webhook and SMS.
type SendGrid struct {
	Client   *http.Client
	Sealer   *Sealer
	Attempts int                 // default 3
	Backoff  time.Duration       // first delay, doubled each retry; default 1s
	Sleep    func(time.Duration) // injectable for tests
	BaseURL  string              // injectable for tests; defaults to the real SendGrid API
}

const sendGridBaseURL = "https://api.sendgrid.com"

type sendGridAddress struct {
	Email string `json:"email"`
}

type sendGridPersonalization struct {
	To []sendGridAddress `json:"to"`
}

type sendGridContent struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type sendGridMessage struct {
	Personalizations []sendGridPersonalization `json:"personalizations"`
	From             sendGridAddress           `json:"from"`
	Subject          string                    `json:"subject"`
	Content          []sendGridContent         `json:"content"`
}

// Send implements Notifier.
func (g *SendGrid) Send(ctx context.Context, ch models.NotificationChannel, p Payload) error {
	var cfg SendGridConfig
	if err := json.Unmarshal([]byte(ch.Config), &cfg); err != nil || cfg.From == "" || len(cfg.To) == 0 {
		return errors.New("channel has no valid sendgrid config")
	}
	var apiKey string
	if cfg.APIKeyEnc != "" && g.Sealer != nil {
		k, err := g.Sealer.Open(cfg.APIKeyEnc)
		if err != nil {
			return errors.New("cannot decrypt channel secret")
		}
		apiKey = k
	}

	to := make([]sendGridAddress, len(cfg.To))
	for i, addr := range cfg.To {
		to[i] = sendGridAddress{Email: addr}
	}
	msg := sendGridMessage{
		Personalizations: []sendGridPersonalization{{To: to}},
		From:             sendGridAddress{Email: cfg.From},
		Subject:          fmt.Sprintf("[Argus] %s: %s", strings.ToUpper(p.Status), p.RuleName),
		Content:          []sendGridContent{{Type: "text/plain", Value: sendGridBody(p)}},
	}
	body, err := json.Marshal(msg)
	if err != nil {
		return err
	}

	base := g.BaseURL
	if base == "" {
		base = sendGridBaseURL
	}
	target := base + "/v3/mail/send"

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
		retry, err := g.post(ctx, client, target, apiKey, body)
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

func (g *SendGrid) post(ctx context.Context, c *http.Client, target, apiKey string, body []byte) (retry bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	resp, err := c.Do(req)
	if err != nil {
		return true, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode/100 == 2:
		return false, nil
	case resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests:
		return true, fmt.Errorf("sendgrid returned %d", resp.StatusCode)
	default:
		return false, fmt.Errorf("sendgrid returned %d", resp.StatusCode)
	}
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
