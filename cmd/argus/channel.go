package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"time"
)

// channelClient talks to a running Argus server as an admin user, same shape
// as apikeyClient -- there's no other caller yet to justify sharing one.
type channelClient struct {
	base string
	http *http.Client
	in   io.Reader
	out  io.Writer
	// token is a bearer access token from login; apiKey, when set, is sent
	// as X-Argus-Key instead and login becomes a no-op. An editor-role API
	// key (see "argus apikey create -role editor") can manage channels and
	// alert rules without ever needing ARGUS_EMAIL/ARGUS_PASSWORD.
	token  string
	apiKey string
}

type channelView struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	URLHost    string   `json:"url_host,omitempty"`
	SMTPHost   string   `json:"smtp_host,omitempty"`
	AccountSID string   `json:"account_sid,omitempty"`
	From       string   `json:"from,omitempty"`
	To         []string `json:"to,omitempty"`
	HasSecret  bool     `json:"has_secret"`
	CreatedAt  string   `json:"created_at"`
	UpdatedAt  string   `json:"updated_at"`
}

// channelInput mirrors internal/api/alerts.go's channelInput: the one JSON
// shape POST and PUT /channels both take.
type channelInput struct {
	Name string `json:"name"`
	Type string `json:"type"`

	URL string `json:"url"`

	SMTPHost string `json:"smtp_host"`
	SMTPPort int    `json:"smtp_port"`
	Username string `json:"username"`

	AccountSID string `json:"account_sid"`

	From string   `json:"from"`
	To   []string `json:"to"`

	Secret *string `json:"secret"`
}

func (c *channelClient) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/api/v1"+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	switch {
	case c.apiKey != "":
		req.Header.Set("X-Argus-Key", c.apiKey)
	case c.token != "":
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		var e struct {
			Error struct{ Message string } `json:"error"`
		}
		if json.Unmarshal(b, &e) == nil && e.Error.Message != "" {
			return fmt.Errorf("%s (HTTP %d)", e.Error.Message, resp.StatusCode)
		}
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if out != nil && len(b) > 0 {
		return json.Unmarshal(b, out)
	}
	return nil
}

// login is a no-op when the client has an API key: it already authenticates
// every request with X-Argus-Key instead of a bearer token.
func (c *channelClient) login(ctx context.Context, email, password string) error {
	if c.apiKey != "" {
		return nil
	}
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if err := c.do(ctx, http.MethodPost, "/auth/login", map[string]string{"email": email, "password": password}, &tok); err != nil {
		return fmt.Errorf("login: %w", err)
	}
	c.token = tok.AccessToken
	return nil
}

func (c *channelClient) list(ctx context.Context) ([]channelView, error) {
	var cs []channelView
	if err := c.do(ctx, http.MethodGet, "/channels", nil, &cs); err != nil {
		return nil, err
	}
	return cs, nil
}

func (c *channelClient) find(ctx context.Context, id string) (channelView, error) {
	cs, err := c.list(ctx)
	if err != nil {
		return channelView{}, err
	}
	for _, ch := range cs {
		if ch.ID == id {
			return ch, nil
		}
	}
	return channelView{}, fmt.Errorf("no such channel %q", id)
}

func (c *channelClient) create(ctx context.Context, in channelInput) (channelView, error) {
	var out channelView
	if err := c.do(ctx, http.MethodPost, "/channels", in, &out); err != nil {
		return channelView{}, err
	}
	return out, nil
}

func (c *channelClient) update(ctx context.Context, id string, in channelInput) (channelView, error) {
	var out channelView
	if err := c.do(ctx, http.MethodPut, "/channels/"+url.PathEscape(id), in, &out); err != nil {
		return channelView{}, err
	}
	return out, nil
}

func (c *channelClient) delete(ctx context.Context, id string, yes bool) error {
	if !yes {
		fmt.Fprintf(c.out, "Delete channel %s? [y/N] ", id)
		line, _ := bufio.NewReader(c.in).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			return errors.New("aborted")
		}
	}
	return c.do(ctx, http.MethodDelete, "/channels/"+url.PathEscape(id), nil, nil)
}

func (c *channelClient) test(ctx context.Context, id string) error {
	var out struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := c.do(ctx, http.MethodPost, "/channels/"+url.PathEscape(id)+"/test", nil, &out); err != nil {
		return err
	}
	if !out.OK {
		return errors.New(out.Error)
	}
	return nil
}

func printChannelTable(out io.Writer, cs []channelView) {
	if len(cs) == 0 {
		fmt.Fprintln(out, "no notification channels")
		return
	}
	for _, c := range cs {
		dest := c.URLHost
		switch c.Type {
		case "email":
			dest = c.SMTPHost + " from " + c.From + " to " + strings.Join(c.To, ",")
		case "sms":
			dest = c.AccountSID + " from " + c.From + " to " + strings.Join(c.To, ",")
		case "sendgrid":
			dest = "from " + c.From + " to " + strings.Join(c.To, ",")
		}
		secret := "no secret"
		if c.HasSecret {
			secret = "has secret"
		}
		fmt.Fprintf(out, "%s  %-20s %-9s %-50s %s  created %s\n", c.ID, c.Name, c.Type, dest, secret, c.CreatedAt)
	}
}

// splitCSV splits a comma-separated flag value, trimming whitespace and
// dropping empty tokens. A blank input yields a nil (not empty-but-non-nil)
// slice, so callers can tell "not set" apart from "set to nothing".
func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var out []string
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// readSecret resolves a -secret flag value: "-" reads one line from stdin
// (trimmed), so a secret need not sit in shell history or a process list.
func readSecret(in io.Reader, v string) (string, error) {
	if v != "-" {
		return v, nil
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && line == "" {
		return "", fmt.Errorf("reading secret from stdin: %w", err)
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// channelAdminClient builds a client authenticated either by ARGUS_API_KEY
// (an editor-role API key, sent as X-Argus-Key, no login needed) or by
// ARGUS_EMAIL/ARGUS_PASSWORD (a human login). When an API key is set, the
// returned email/password are non-empty sentinels so callers' usual
// "both must be set" check still passes; login() then no-ops.
func channelAdminClient(url string) (*channelClient, string, string) {
	c := &channelClient{base: strings.TrimRight(url, "/"), http: &http.Client{Timeout: 30 * time.Second},
		in: os.Stdin, out: os.Stdout}
	if key := os.Getenv("ARGUS_API_KEY"); key != "" {
		c.apiKey = key
		return c, "api-key", "api-key"
	}
	return c, os.Getenv("ARGUS_EMAIL"), os.Getenv("ARGUS_PASSWORD")
}

const channelUsage = `usage: argus channel list
       argus channel create <name> -type webhook|email|sms|sendgrid [flags]
       argus channel update <id> [flags]
       argus channel delete <id> [-yes]
       argus channel test <id>

flags (create/update):
  -url V         server URL                         (default http://localhost:8080)
  -name V        rename (update only; defaults to the existing name)
  -type V        webhook, email, sms, or sendgrid    (update: defaults to the existing type)
  -webhook-url V destination URL                     (webhook)
  -smtp-host V, -smtp-port N, -username V             (email)
  -account-sid V                                      (sms)
  -from V, -to A,B,C                                  (email, sms, sendgrid)
  -secret V      signing secret / password / token / API key; "-" reads one line from stdin
  -clear-secret  remove the stored secret (update only)
`

// channelFlags holds the flag.FlagSet pointers shared by "channel create" and
// "channel update", so the merge behavior below is unit-testable without
// going through runChannel's os.Stdin/os.Stdout/os.Getenv plumbing.
type channelFlags struct {
	fs                                              *flag.FlagSet
	typ, webhookURL, smtpHost, username, accountSID *string
	smtpPort                                        *int
	from, to, secret                                *string
	clearSecret                                     *bool
}

func newChannelFlags(fs *flag.FlagSet) *channelFlags {
	return &channelFlags{
		fs:          fs,
		typ:         fs.String("type", "", "webhook, email, sms, or sendgrid"),
		webhookURL:  fs.String("webhook-url", "", "destination URL (webhook)"),
		smtpHost:    fs.String("smtp-host", "", "SMTP host (email)"),
		smtpPort:    fs.Int("smtp-port", 0, "SMTP port (email)"),
		username:    fs.String("username", "", "SMTP username (email)"),
		accountSID:  fs.String("account-sid", "", "Twilio account SID (sms)"),
		from:        fs.String("from", "", "sender (email, sms, sendgrid)"),
		to:          fs.String("to", "", "comma-separated recipients (email, sms, sendgrid)"),
		secret:      fs.String("secret", "", `signing secret / password / token / API key; "-" reads stdin`),
		clearSecret: fs.Bool("clear-secret", false, "remove the stored secret (update only)"),
	}
}

// applyAll copies every flag's current value onto in (used for create, where
// every field is explicit).
func (cf *channelFlags) applyAll(in *channelInput) {
	in.URL, in.SMTPHost, in.SMTPPort = *cf.webhookURL, *cf.smtpHost, *cf.smtpPort
	in.Username, in.AccountSID = *cf.username, *cf.accountSID
	in.From, in.To = *cf.from, splitCSV(*cf.to)
}

// applyVisited overwrites only the fields whose flag the user actually
// passed (used for update, which seeds in.Name/in.Type from the current
// channel and otherwise relies on the server's own partial-update merge).
func (cf *channelFlags) applyVisited(in *channelInput) {
	cf.fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "webhook-url":
			in.URL = *cf.webhookURL
		case "smtp-host":
			in.SMTPHost = *cf.smtpHost
		case "smtp-port":
			in.SMTPPort = *cf.smtpPort
		case "username":
			in.Username = *cf.username
		case "account-sid":
			in.AccountSID = *cf.accountSID
		case "from":
			in.From = *cf.from
		case "to":
			in.To = splitCSV(*cf.to)
		}
	})
}

// applySecret sets in.Secret per -secret/-clear-secret, reading stdin when
// -secret is "-".
func (cf *channelFlags) applySecret(in *channelInput, stdin io.Reader) error {
	switch {
	case *cf.clearSecret:
		empty := ""
		in.Secret = &empty
	case *cf.secret != "":
		v, err := readSecret(stdin, *cf.secret)
		if err != nil {
			return err
		}
		in.Secret = &v
	}
	return nil
}

func runChannel(args []string, log *slog.Logger) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, channelUsage)
		return 2
	}
	sub, rest := args[0], args[1:]

	fs := flag.NewFlagSet("channel "+sub, flag.ContinueOnError)
	srv := fs.String("url", envOr("ARGUS_URL", "http://localhost:8080"), "Argus server URL")

	switch sub {
	case "list":
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		c, email, pw := channelAdminClient(*srv)
		if email == "" || pw == "" {
			fmt.Fprintln(os.Stderr, "argus channel: set ARGUS_EMAIL and ARGUS_PASSWORD, or ARGUS_API_KEY")
			return 2
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if err := c.login(ctx, email, pw); err != nil {
			log.Error("channel list", "err", err)
			return 1
		}
		cs, err := c.list(ctx)
		if err != nil {
			fmt.Fprintln(os.Stderr, "argus channel list:", err)
			return 1
		}
		printChannelTable(c.out, cs)
		return 0

	case "create":
		cf := newChannelFlags(fs)
		if err := fs.Parse(rest); err != nil || fs.NArg() != 1 || *cf.typ == "" {
			fmt.Fprint(os.Stderr, channelUsage)
			return 2
		}
		c, email, pw := channelAdminClient(*srv)
		if email == "" || pw == "" {
			fmt.Fprintln(os.Stderr, "argus channel: set ARGUS_EMAIL and ARGUS_PASSWORD, or ARGUS_API_KEY")
			return 2
		}
		in := channelInput{Name: fs.Arg(0), Type: *cf.typ}
		cf.applyAll(&in)
		if err := cf.applySecret(&in, os.Stdin); err != nil {
			fmt.Fprintln(os.Stderr, "argus channel create:", err)
			return 1
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if err := c.login(ctx, email, pw); err != nil {
			log.Error("channel create", "err", err)
			return 1
		}
		view, err := c.create(ctx, in)
		if err != nil {
			fmt.Fprintln(os.Stderr, "argus channel create:", err)
			return 1
		}
		fmt.Fprintf(c.out, "created %s (id %s)\n", view.Name, view.ID)
		return 0

	case "update":
		name := fs.String("name", "", "rename (defaults to the existing name)")
		cf := newChannelFlags(fs)
		if err := fs.Parse(rest); err != nil || fs.NArg() != 1 {
			fmt.Fprint(os.Stderr, channelUsage)
			return 2
		}
		if *cf.secret != "" && *cf.clearSecret {
			fmt.Fprintln(os.Stderr, "argus channel update: -secret and -clear-secret are mutually exclusive")
			return 2
		}
		c, email, pw := channelAdminClient(*srv)
		if email == "" || pw == "" {
			fmt.Fprintln(os.Stderr, "argus channel: set ARGUS_EMAIL and ARGUS_PASSWORD, or ARGUS_API_KEY")
			return 2
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if err := c.login(ctx, email, pw); err != nil {
			log.Error("channel update", "err", err)
			return 1
		}
		id := fs.Arg(0)
		cur, err := c.find(ctx, id)
		if err != nil {
			fmt.Fprintln(os.Stderr, "argus channel update:", err)
			return 1
		}
		in := channelInput{Name: orDefault(*name, cur.Name), Type: orDefault(*cf.typ, cur.Type)}
		cf.applyVisited(&in)
		if err := cf.applySecret(&in, os.Stdin); err != nil {
			fmt.Fprintln(os.Stderr, "argus channel update:", err)
			return 1
		}
		view, err := c.update(ctx, id, in)
		if err != nil {
			fmt.Fprintln(os.Stderr, "argus channel update:", err)
			return 1
		}
		fmt.Fprintf(c.out, "updated %s (id %s)\n", view.Name, view.ID)
		return 0

	case "delete":
		yes := fs.Bool("yes", false, "do not ask for confirmation")
		if err := fs.Parse(rest); err != nil || fs.NArg() != 1 {
			fmt.Fprintln(os.Stderr, "usage: argus channel delete <id> [-yes]")
			return 2
		}
		c, email, pw := channelAdminClient(*srv)
		if email == "" || pw == "" {
			fmt.Fprintln(os.Stderr, "argus channel: set ARGUS_EMAIL and ARGUS_PASSWORD, or ARGUS_API_KEY")
			return 2
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if err := c.login(ctx, email, pw); err != nil {
			log.Error("channel delete", "err", err)
			return 1
		}
		if err := c.delete(ctx, fs.Arg(0), *yes); err != nil {
			fmt.Fprintln(os.Stderr, "argus channel delete:", err)
			return 1
		}
		fmt.Fprintln(c.out, "deleted")
		return 0

	case "test":
		if err := fs.Parse(rest); err != nil || fs.NArg() != 1 {
			fmt.Fprintln(os.Stderr, "usage: argus channel test <id>")
			return 2
		}
		c, email, pw := channelAdminClient(*srv)
		if email == "" || pw == "" {
			fmt.Fprintln(os.Stderr, "argus channel: set ARGUS_EMAIL and ARGUS_PASSWORD, or ARGUS_API_KEY")
			return 2
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if err := c.login(ctx, email, pw); err != nil {
			log.Error("channel test", "err", err)
			return 1
		}
		if err := c.test(ctx, fs.Arg(0)); err != nil {
			fmt.Fprintln(os.Stderr, "argus channel test:", err)
			return 1
		}
		fmt.Fprintln(c.out, "ok")
		return 0
	}

	fmt.Fprintf(os.Stderr, "unknown channel subcommand %q\n\n%s", sub, channelUsage)
	return 2
}

// orDefault returns v, or def when v is blank.
func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
