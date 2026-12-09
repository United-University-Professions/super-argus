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
	"strconv"
	"strings"
	"time"
)

// alertClient talks to a running Argus server as an admin/editor user, same
// shape as apikeyClient/channelClient -- there's no other caller yet to
// justify sharing one.
type alertClient struct {
	base string
	http *http.Client
	in   io.Reader
	out  io.Writer
	// token is a bearer access token from login; apiKey, when set, is sent
	// as X-Argus-Key instead and login becomes a no-op.
	token  string
	apiKey string
}

// alertRuleInput mirrors internal/api/alerts.go's alertRuleInput: the one
// JSON shape POST and PUT /alert-rules both take.
type alertRuleInput struct {
	Name             string   `json:"name"`
	Query            string   `json:"query"`
	Comparator       string   `json:"comparator"`
	Threshold        float64  `json:"threshold"`
	Window           string   `json:"window"`
	ForDuration      string   `json:"for_duration"`
	Cooldown         string   `json:"cooldown"`
	Enabled          *bool    `json:"enabled"`
	NotifyChannelIDs []string `json:"notify_channel_ids"`

	Services      []string `json:"services"`
	Level         string   `json:"level"`
	LevelAndAbove bool     `json:"level_and_above"`
	MatchText     string   `json:"match_text"`
	ExcludeText   string   `json:"exclude_text"`
	SendLogs      bool     `json:"send_logs"`
	MaxLogLines   int      `json:"max_log_lines"`
}

type alertStateView struct {
	State     string  `json:"state"`
	LastValue float64 `json:"last_value"`
	LastError string  `json:"last_error"`
}

type alertRuleView struct {
	ID               string         `json:"id"`
	Name             string         `json:"name"`
	Query            string         `json:"query"`
	Comparator       string         `json:"comparator"`
	Threshold        float64        `json:"threshold"`
	Window           string         `json:"window"`
	ForDuration      string         `json:"for_duration"`
	Cooldown         string         `json:"cooldown"`
	Enabled          bool           `json:"enabled"`
	NotifyChannelIDs []string       `json:"notify_channel_ids"`
	Services         []string       `json:"services"`
	Level            string         `json:"level"`
	LevelAndAbove    bool           `json:"level_and_above"`
	MatchText        string         `json:"match_text"`
	ExcludeText      string         `json:"exclude_text"`
	SendLogs         bool           `json:"send_logs"`
	MaxLogLines      int            `json:"max_log_lines"`
	State            alertStateView `json:"state"`
	CreatedAt        string         `json:"created_at"`
}

type alertEventView struct {
	RuleName    string  `json:"rule_name"`
	State       string  `json:"state"`
	Value       float64 `json:"value"`
	At          string  `json:"at"`
	Notified    bool    `json:"notified"`
	NotifyError string  `json:"notify_error"`
}

func (c *alertClient) do(ctx context.Context, method, path string, in, out any) error {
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
func (c *alertClient) login(ctx context.Context, email, password string) error {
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

func (c *alertClient) list(ctx context.Context) ([]alertRuleView, error) {
	var rules []alertRuleView
	if err := c.do(ctx, http.MethodGet, "/alert-rules", nil, &rules); err != nil {
		return nil, err
	}
	return rules, nil
}

func (c *alertClient) get(ctx context.Context, id string) (alertRuleView, error) {
	var rule alertRuleView
	if err := c.do(ctx, http.MethodGet, "/alert-rules/"+url.PathEscape(id), nil, &rule); err != nil {
		return alertRuleView{}, err
	}
	return rule, nil
}

func (c *alertClient) create(ctx context.Context, in alertRuleInput) (alertRuleView, error) {
	var out alertRuleView
	if err := c.do(ctx, http.MethodPost, "/alert-rules", in, &out); err != nil {
		return alertRuleView{}, err
	}
	return out, nil
}

func (c *alertClient) update(ctx context.Context, id string, in alertRuleInput) (alertRuleView, error) {
	var out alertRuleView
	if err := c.do(ctx, http.MethodPut, "/alert-rules/"+url.PathEscape(id), in, &out); err != nil {
		return alertRuleView{}, err
	}
	return out, nil
}

func (c *alertClient) delete(ctx context.Context, id string, yes bool) error {
	if !yes {
		fmt.Fprintf(c.out, "Delete alert rule %s? [y/N] ", id)
		line, _ := bufio.NewReader(c.in).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			return errors.New("aborted")
		}
	}
	return c.do(ctx, http.MethodDelete, "/alert-rules/"+url.PathEscape(id), nil, nil)
}

func (c *alertClient) events(ctx context.Context, ruleID string, limit int) ([]alertEventView, error) {
	q := url.Values{}
	if ruleID != "" {
		q.Set("rule_id", ruleID)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	path := "/alert-events"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var evs []alertEventView
	if err := c.do(ctx, http.MethodGet, path, nil, &evs); err != nil {
		return nil, err
	}
	return evs, nil
}

// resolveChannels maps each token in ids to a channel id, accepting either an
// id or an exact (case-insensitive) channel name so a user needn't look up
// UUIDs first with "argus channel list".
func (c *alertClient) resolveChannels(ctx context.Context, tokens []string) ([]string, error) {
	if len(tokens) == 0 {
		return tokens, nil
	}
	var cs []channelView
	if err := c.do(ctx, http.MethodGet, "/channels", nil, &cs); err != nil {
		return nil, fmt.Errorf("resolving channels: %w", err)
	}
	byID := make(map[string]bool, len(cs))
	byName := make(map[string]string, len(cs))
	for _, ch := range cs {
		byID[ch.ID] = true
		byName[strings.ToLower(ch.Name)] = ch.ID
	}
	out := make([]string, 0, len(tokens))
	for _, t := range tokens {
		switch {
		case byID[t]:
			out = append(out, t)
		case byName[strings.ToLower(t)] != "":
			out = append(out, byName[strings.ToLower(t)])
		default:
			return nil, fmt.Errorf("unknown channel: %q", t)
		}
	}
	return out, nil
}

func printRuleTable(out io.Writer, rules []alertRuleView) {
	if len(rules) == 0 {
		fmt.Fprintln(out, "no alert rules")
		return
	}
	for _, r := range rules {
		cond := fmt.Sprintf("%s %s %g", r.Query, r.Comparator, r.Threshold)
		if len(r.Services) > 0 {
			cond = fmt.Sprintf("services=%s level=%s", strings.Join(r.Services, ","), r.Level)
		}
		enabled := "enabled"
		if !r.Enabled {
			enabled = "disabled"
		}
		fmt.Fprintf(out, "%s  %-24s %-8s %-8s %-50s window=%s\n", r.ID, r.Name, enabled, r.State.State, cond, r.Window)
	}
}

func printRuleDetail(out io.Writer, r alertRuleView) {
	fmt.Fprintf(out, "id:         %s\n", r.ID)
	fmt.Fprintf(out, "name:       %s\n", r.Name)
	if len(r.Services) > 0 {
		fmt.Fprintf(out, "services:   %s\n", strings.Join(r.Services, ","))
		fmt.Fprintf(out, "level:      %s (and above: %t)\n", r.Level, r.LevelAndAbove)
		if r.MatchText != "" {
			fmt.Fprintf(out, "match:      %s\n", r.MatchText)
		}
		if r.ExcludeText != "" {
			fmt.Fprintf(out, "exclude:    %s\n", r.ExcludeText)
		}
		fmt.Fprintf(out, "send logs:  %t (max %d lines)\n", r.SendLogs, r.MaxLogLines)
	} else {
		fmt.Fprintf(out, "query:      %s\n", r.Query)
	}
	fmt.Fprintf(out, "comparator: %s %g\n", r.Comparator, r.Threshold)
	fmt.Fprintf(out, "window:     %s  for: %s  cooldown: %s\n", r.Window, r.ForDuration, r.Cooldown)
	fmt.Fprintf(out, "enabled:    %t\n", r.Enabled)
	fmt.Fprintf(out, "channels:   %s\n", strings.Join(r.NotifyChannelIDs, ","))
	fmt.Fprintf(out, "state:      %s  last value: %g\n", r.State.State, r.State.LastValue)
	if r.State.LastError != "" {
		fmt.Fprintf(out, "last error: %s\n", r.State.LastError)
	}
	fmt.Fprintf(out, "created:    %s\n", r.CreatedAt)
}

func printEventTable(out io.Writer, evs []alertEventView) {
	if len(evs) == 0 {
		fmt.Fprintln(out, "no alert events")
		return
	}
	for _, e := range evs {
		notified := "notified"
		if e.NotifyError != "" {
			notified = "notify failed: " + e.NotifyError
		} else if !e.Notified {
			notified = "no channels"
		}
		fmt.Fprintf(out, "%s  %-24s %-8s value=%g  %s\n", e.At, e.RuleName, e.State, e.Value, notified)
	}
}

// alertAdminClient builds a client authenticated either by ARGUS_API_KEY (a
// viewer/editor-role API key, sent as X-Argus-Key, no login needed) or by
// ARGUS_EMAIL/ARGUS_PASSWORD (a human login). When an API key is set, the
// returned email/password are non-empty sentinels so callers' usual
// "both must be set" check still passes; login() then no-ops.
func alertAdminClient(url string) (*alertClient, string, string) {
	c := &alertClient{base: strings.TrimRight(url, "/"), http: &http.Client{Timeout: 30 * time.Second},
		in: os.Stdin, out: os.Stdout}
	if key := os.Getenv("ARGUS_API_KEY"); key != "" {
		c.apiKey = key
		return c, "api-key", "api-key"
	}
	return c, os.Getenv("ARGUS_EMAIL"), os.Getenv("ARGUS_PASSWORD")
}

const alertUsage = `usage: argus alert list
       argus alert get <id>
       argus alert create <name> [flags]
       argus alert update <id> [flags]
       argus alert delete <id> [-yes]
       argus alert events [-rule-id ID] [-limit N]

flags (create/update):
  -url V            server URL                              (default http://localhost:8080)
  -query V          raw metric query, e.g. count_over_time({service="api"}[5m])
  -services A,B      service-based rule (ignores -query; takes priority over it)
  -level V, -level-and-above, -match-text V, -exclude-text V, -send-logs, -max-log-lines N
                     (with -services)
  -comparator V      gt, gte, lt, lte, or eq
  -threshold N
  -window V, -for V, -cooldown V   durations, e.g. 5m, 1h
  -enabled           default true; pass -enabled=false to disable
  -channels A,B      notification channel ids or names (comma-separated)

On update, only the flags given are changed; the rest keep their current
value. Passing -query (without -services) switches the rule to raw-query
mode and clears -services.
`

// alertFlags holds the flag.FlagSet and the pointers needed by both create
// and update, so the two subcommands can share one definition.
type alertFlags struct {
	fs                                      *flag.FlagSet
	query, comparator, window, forDur, cool *string
	threshold                               *float64
	enabled                                 *bool
	services, level, matchText, excludeText *string
	levelAndAbove, sendLogs                 *bool
	maxLogLines                             *int
	channels                                *string
}

func newAlertFlags(fs *flag.FlagSet, enabledDefault bool) *alertFlags {
	return &alertFlags{
		fs:            fs,
		query:         fs.String("query", "", "raw metric query"),
		comparator:    fs.String("comparator", "", "gt, gte, lt, lte, or eq"),
		threshold:     fs.Float64("threshold", 0, "threshold value"),
		window:        fs.String("window", "", "evaluation window, e.g. 5m"),
		forDur:        fs.String("for", "", "how long a breach must persist before firing"),
		cool:          fs.String("cooldown", "", "minimum time between re-notifications"),
		enabled:       fs.Bool("enabled", enabledDefault, "whether the rule is active"),
		services:      fs.String("services", "", "comma-separated services (simple rule)"),
		level:         fs.String("level", "", "minimum log level (simple rule)"),
		levelAndAbove: fs.Bool("level-and-above", false, "match level and above, not just equal"),
		matchText:     fs.String("match-text", "", "require this substring in the log line"),
		excludeText:   fs.String("exclude-text", "", "exclude lines containing this substring"),
		sendLogs:      fs.Bool("send-logs", false, "attach sample log lines to notifications"),
		maxLogLines:   fs.Int("max-log-lines", 0, "max attached log lines (0 = server default)"),
		channels:      fs.String("channels", "", "comma-separated notification channel ids or names"),
	}
}

// apply copies every flag's current value onto in (used for create, where
// every field is explicit).
func (a *alertFlags) apply(in *alertRuleInput) {
	in.Query, in.Comparator, in.Threshold = *a.query, *a.comparator, *a.threshold
	in.Window, in.ForDuration, in.Cooldown = *a.window, *a.forDur, *a.cool
	in.Enabled = a.enabled
	in.Services = splitCSV(*a.services)
	in.Level, in.LevelAndAbove = *a.level, *a.levelAndAbove
	in.MatchText, in.ExcludeText = *a.matchText, *a.excludeText
	in.SendLogs, in.MaxLogLines = *a.sendLogs, *a.maxLogLines
}

// applyVisited overwrites only the fields whose flag the user actually
// passed (used for update, which seeds in from the current rule).
func (a *alertFlags) applyVisited(in *alertRuleInput) {
	a.fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "query":
			in.Query = *a.query
			if *a.services == "" {
				in.Services = nil // -query alone forces raw-query mode
			}
		case "comparator":
			in.Comparator = *a.comparator
		case "threshold":
			in.Threshold = *a.threshold
		case "window":
			in.Window = *a.window
		case "for":
			in.ForDuration = *a.forDur
		case "cooldown":
			in.Cooldown = *a.cool
		case "enabled":
			in.Enabled = a.enabled
		case "services":
			in.Services = splitCSV(*a.services)
		case "level":
			in.Level = *a.level
		case "level-and-above":
			in.LevelAndAbove = *a.levelAndAbove
		case "match-text":
			in.MatchText = *a.matchText
		case "exclude-text":
			in.ExcludeText = *a.excludeText
		case "send-logs":
			in.SendLogs = *a.sendLogs
		case "max-log-lines":
			in.MaxLogLines = *a.maxLogLines
		}
	})
}

func runAlert(args []string, log *slog.Logger) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, alertUsage)
		return 2
	}
	sub, rest := args[0], args[1:]

	fs := flag.NewFlagSet("alert "+sub, flag.ContinueOnError)
	srv := fs.String("url", envOr("ARGUS_URL", "http://localhost:8080"), "Argus server URL")

	switch sub {
	case "list":
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		c, email, pw := alertAdminClient(*srv)
		if email == "" || pw == "" {
			fmt.Fprintln(os.Stderr, "argus alert: set ARGUS_EMAIL and ARGUS_PASSWORD, or ARGUS_API_KEY")
			return 2
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if err := c.login(ctx, email, pw); err != nil {
			log.Error("alert list", "err", err)
			return 1
		}
		rules, err := c.list(ctx)
		if err != nil {
			fmt.Fprintln(os.Stderr, "argus alert list:", err)
			return 1
		}
		printRuleTable(c.out, rules)
		return 0

	case "get":
		if err := fs.Parse(rest); err != nil || fs.NArg() != 1 {
			fmt.Fprintln(os.Stderr, "usage: argus alert get <id>")
			return 2
		}
		c, email, pw := alertAdminClient(*srv)
		if email == "" || pw == "" {
			fmt.Fprintln(os.Stderr, "argus alert: set ARGUS_EMAIL and ARGUS_PASSWORD, or ARGUS_API_KEY")
			return 2
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if err := c.login(ctx, email, pw); err != nil {
			log.Error("alert get", "err", err)
			return 1
		}
		rule, err := c.get(ctx, fs.Arg(0))
		if err != nil {
			fmt.Fprintln(os.Stderr, "argus alert get:", err)
			return 1
		}
		printRuleDetail(c.out, rule)
		return 0

	case "create":
		af := newAlertFlags(fs, true)
		if err := fs.Parse(rest); err != nil || fs.NArg() != 1 {
			fmt.Fprint(os.Stderr, alertUsage)
			return 2
		}
		c, email, pw := alertAdminClient(*srv)
		if email == "" || pw == "" {
			fmt.Fprintln(os.Stderr, "argus alert: set ARGUS_EMAIL and ARGUS_PASSWORD, or ARGUS_API_KEY")
			return 2
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if err := c.login(ctx, email, pw); err != nil {
			log.Error("alert create", "err", err)
			return 1
		}
		chIDs, err := c.resolveChannels(ctx, splitCSV(*af.channels))
		if err != nil {
			fmt.Fprintln(os.Stderr, "argus alert create:", err)
			return 1
		}
		in := alertRuleInput{Name: fs.Arg(0), NotifyChannelIDs: chIDs}
		af.apply(&in)
		rule, err := c.create(ctx, in)
		if err != nil {
			fmt.Fprintln(os.Stderr, "argus alert create:", err)
			return 1
		}
		fmt.Fprintf(c.out, "created %s (id %s)\n", rule.Name, rule.ID)
		return 0

	case "update":
		name := fs.String("name", "", "rename (defaults to the existing name)")
		af := newAlertFlags(fs, true)
		if err := fs.Parse(rest); err != nil || fs.NArg() != 1 {
			fmt.Fprint(os.Stderr, alertUsage)
			return 2
		}
		c, email, pw := alertAdminClient(*srv)
		if email == "" || pw == "" {
			fmt.Fprintln(os.Stderr, "argus alert: set ARGUS_EMAIL and ARGUS_PASSWORD, or ARGUS_API_KEY")
			return 2
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if err := c.login(ctx, email, pw); err != nil {
			log.Error("alert update", "err", err)
			return 1
		}
		id := fs.Arg(0)
		cur, err := c.get(ctx, id)
		if err != nil {
			fmt.Fprintln(os.Stderr, "argus alert update:", err)
			return 1
		}
		in := alertRuleInput{
			Name: orDefault(*name, cur.Name), Query: cur.Query, Comparator: cur.Comparator, Threshold: cur.Threshold,
			Window: cur.Window, ForDuration: cur.ForDuration, Cooldown: cur.Cooldown, Enabled: &cur.Enabled,
			NotifyChannelIDs: cur.NotifyChannelIDs, Services: cur.Services, Level: cur.Level,
			LevelAndAbove: cur.LevelAndAbove, MatchText: cur.MatchText, ExcludeText: cur.ExcludeText,
			SendLogs: cur.SendLogs, MaxLogLines: cur.MaxLogLines,
		}
		af.applyVisited(&in)
		if fs.Lookup("channels").Value.String() != "" {
			chIDs, err := c.resolveChannels(ctx, splitCSV(*af.channels))
			if err != nil {
				fmt.Fprintln(os.Stderr, "argus alert update:", err)
				return 1
			}
			in.NotifyChannelIDs = chIDs
		}
		rule, err := c.update(ctx, id, in)
		if err != nil {
			fmt.Fprintln(os.Stderr, "argus alert update:", err)
			return 1
		}
		fmt.Fprintf(c.out, "updated %s (id %s)\n", rule.Name, rule.ID)
		return 0

	case "delete":
		yes := fs.Bool("yes", false, "do not ask for confirmation")
		if err := fs.Parse(rest); err != nil || fs.NArg() != 1 {
			fmt.Fprintln(os.Stderr, "usage: argus alert delete <id> [-yes]")
			return 2
		}
		c, email, pw := alertAdminClient(*srv)
		if email == "" || pw == "" {
			fmt.Fprintln(os.Stderr, "argus alert: set ARGUS_EMAIL and ARGUS_PASSWORD, or ARGUS_API_KEY")
			return 2
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if err := c.login(ctx, email, pw); err != nil {
			log.Error("alert delete", "err", err)
			return 1
		}
		if err := c.delete(ctx, fs.Arg(0), *yes); err != nil {
			fmt.Fprintln(os.Stderr, "argus alert delete:", err)
			return 1
		}
		fmt.Fprintln(c.out, "deleted")
		return 0

	case "events":
		ruleID := fs.String("rule-id", "", "only show events for this rule")
		limit := fs.Int("limit", 100, "max events to show (1-500)")
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		c, email, pw := alertAdminClient(*srv)
		if email == "" || pw == "" {
			fmt.Fprintln(os.Stderr, "argus alert: set ARGUS_EMAIL and ARGUS_PASSWORD, or ARGUS_API_KEY")
			return 2
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if err := c.login(ctx, email, pw); err != nil {
			log.Error("alert events", "err", err)
			return 1
		}
		evs, err := c.events(ctx, *ruleID, *limit)
		if err != nil {
			fmt.Fprintln(os.Stderr, "argus alert events:", err)
			return 1
		}
		printEventTable(c.out, evs)
		return 0
	}

	fmt.Fprintf(os.Stderr, "unknown alert subcommand %q\n\n%s", sub, alertUsage)
	return 2
}
