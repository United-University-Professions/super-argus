package ruler

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/cragone/Super-Argus/internal/models"
	"github.com/cragone/Super-Argus/internal/query"
	"github.com/stretchr/testify/require"
)

func simpleRule(mut func(*models.AlertRule)) *models.AlertRule {
	r := &models.AlertRule{
		Name: "api errors", Services: `["api"]`, Comparator: "gte", Threshold: 5, Window: "5m",
		Cooldown: "0s", ForDuration: "0s", MaxLogLines: 50,
	}
	if mut != nil {
		mut(r)
	}
	return r
}

func TestBuildQuery(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*models.AlertRule)
		want string
	}{
		{"any level", nil, `sum(count_over_time({service="api"} [5m]))`},
		{"exact level", func(r *models.AlertRule) { r.Level = "error" },
			`sum(count_over_time({service="api", level="error"} [5m]))`},
		{"level and above", func(r *models.AlertRule) { r.Level, r.LevelAndAbove = "warning", true },
			`sum(count_over_time({service="api", level=~"fatal|error|warning"} [5m]))`},
		{"fatal and above is just fatal", func(r *models.AlertRule) { r.Level, r.LevelAndAbove = "fatal", true },
			`sum(count_over_time({service="api", level="fatal"} [5m]))`},
		{"unknown never widens", func(r *models.AlertRule) { r.Level, r.LevelAndAbove = "unknown", true },
			`sum(count_over_time({service="api", level="unknown"} [5m]))`},
		{"several services", func(r *models.AlertRule) { SetServices(r, []string{"api", "web.v2", "api"}) },
			`sum(count_over_time({service=~"api|web\\.v2"} [5m]))`},
		{"include and exclude", func(r *models.AlertRule) { r.MatchText, r.ExcludeText = "timeout", "healthcheck" },
			`sum(count_over_time({service="api"} |= "timeout" != "healthcheck" [5m]))`},
		{"quotes are escaped", func(r *models.AlertRule) { SetServices(r, []string{`a"b`}); r.MatchText = `say "hi" \o/` },
			`sum(count_over_time({service="a\"b"} |= "say \"hi\" \\o/" [5m]))`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := simpleRule(c.mut)
			require.Equal(t, c.want, BuildQuery(r))
			require.NoError(t, Validate(r), "built query must parse")
			require.Equal(t, c.want, r.Query, "Validate stores the built query")
			_, err := query.Parse(Selector(r))
			require.NoError(t, err, "the log-fetch selector must parse as a log query")
		})
	}
}

func TestValidateSimple(t *testing.T) {
	bad := map[string]func(*models.AlertRule){
		"unknown level":   func(r *models.AlertRule) { r.Level = "loud" },
		"too many lines":  func(r *models.AlertRule) { r.MaxLogLines = MaxLogLines + 1 },
		"zero lines":      func(r *models.AlertRule) { r.MaxLogLines = 0 },
		"long text":       func(r *models.AlertRule) { r.MatchText = string(make([]byte, 201)) },
		"bad window":      func(r *models.AlertRule) { r.Window = "soon" },
		"window too long": func(r *models.AlertRule) { r.Window = "2h" },
	}
	for name, mut := range bad {
		t.Run(name, func(t *testing.T) { require.Error(t, Validate(simpleRule(mut))) })
	}
	require.NoError(t, Validate(simpleRule(func(r *models.AlertRule) { r.Level = "error" })))
}

func TestRawRuleIsUntouched(t *testing.T) {
	r := &models.AlertRule{Query: `count_over_time({service="x"}[5m])`, Comparator: "gt", Window: "5m",
		ForDuration: "0s", Cooldown: "0s"}
	require.NoError(t, Validate(r))
	require.Equal(t, `count_over_time({service="x"}[5m])`, r.Query)
}

func TestLevelLabel(t *testing.T) {
	require.Equal(t, "", LevelLabel(simpleRule(nil)))
	require.Equal(t, "error", LevelLabel(simpleRule(func(r *models.AlertRule) { r.Level = "error" })))
	require.Equal(t, "error and above", LevelLabel(simpleRule(func(r *models.AlertRule) { r.Level, r.LevelAndAbove = "error", true })))
	require.Equal(t, "fatal", LevelLabel(simpleRule(func(r *models.AlertRule) { r.Level, r.LevelAndAbove = "fatal", true })))
}

// logsHarness turns the harness rule into a simple rule that asks for log lines.
func logsHarness(t *testing.T, sendLogs bool, maxLines int) (*harness, *Ruler, *query.Request) {
	h := newHarness(t, "0s", "0s")
	h.rule.Services, h.rule.Level, h.rule.LevelAndAbove = `["api"]`, "error", true
	h.rule.SendLogs, h.rule.MaxLogLines = sendLogs, maxLines
	h.rule.Comparator, h.rule.Threshold = "gte", 3
	require.NoError(t, Validate(&h.rule))
	require.NoError(t, h.db.Save(&h.rule).Error)

	r := h.ruler()
	got := &query.Request{}
	r.Logs = func(_ context.Context, req query.Request) (*query.Result, error) {
		*got = req
		base := h.clock.Add(-time.Minute).UnixNano()
		// The engine returns newest first.
		return &query.Result{Entries: []query.Entry{
			{TS: base + 2, Line: "third"}, {TS: base + 1, Line: "second"}, {TS: base, Line: "first"},
		}}, nil
	}
	return h, r, got
}

func TestFiringAttachesLogsOldestFirst(t *testing.T) {
	h, r, req := logsHarness(t, true, 25)
	h.tick(r, 0, 4)
	require.Equal(t, []string{"firing"}, h.statuses())

	h.mu.Lock()
	p := h.hooks[0]
	h.mu.Unlock()
	require.Equal(t, "api", p.Service)
	require.Equal(t, "error and above", p.Level)
	require.Equal(t, "5m", p.Window)
	require.Equal(t, float64(4), p.Value)
	require.False(t, p.At.IsZero())
	require.Len(t, p.Logs, 3)
	require.Equal(t, []string{"first", "second", "third"}, []string{p.Logs[0].Line, p.Logs[1].Line, p.Logs[2].Line})

	require.Equal(t, `{service="api", level=~"fatal|error"}`, req.Query)
	require.Equal(t, 25, req.Limit)
	require.True(t, req.Backward)
	require.Equal(t, h.clock.Add(-5*time.Minute).UnixNano(), req.Start)
}

func TestLogsOnlyWhenAskedAndOnlyOnFiring(t *testing.T) {
	h, r, req := logsHarness(t, false, 25)
	h.tick(r, 0, 4)
	h.mu.Lock()
	require.Empty(t, h.hooks[0].Logs, "send_logs off")
	h.mu.Unlock()
	require.Empty(t, req.Query, "no log query was made")

	h, r, _ = logsHarness(t, true, 25)
	h.tick(r, 0, 4)
	h.tick(r, time.Minute, 0) // resolves
	h.mu.Lock()
	defer h.mu.Unlock()
	require.Equal(t, "resolved", h.hooks[1].Status)
	require.Empty(t, h.hooks[1].Logs, "resolved carries no lines")
	require.Equal(t, "api", h.hooks[1].Service, "but still names the service")
}

func TestLogLookupFailureStillNotifies(t *testing.T) {
	h, r, _ := logsHarness(t, true, 25)
	r.Logs = func(context.Context, query.Request) (*query.Result, error) { return nil, context.DeadlineExceeded }
	h.tick(r, 0, 4)
	require.Equal(t, []string{"firing"}, h.statuses())
}

func TestPayloadJSONOmitsEmptyFields(t *testing.T) {
	raw := &models.AlertRule{Query: "q", Comparator: "gt"}
	b, _ := json.Marshal(Payload(raw, "firing", 1, time.Now()))
	require.NotContains(t, string(b), "service")
	require.NotContains(t, string(b), "logs")
}
