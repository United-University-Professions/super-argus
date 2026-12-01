package api

import (
	"testing"

	"github.com/cragone/Super-Argus/internal/models"
	"github.com/stretchr/testify/require"
)

func TestSimpleAlertRules(t *testing.T) {
	e := newEnv(t)
	editor := e.userToken(models.RoleEditor)

	// A service is enough; the server builds the query and fills defaults.
	rec := e.do("POST", "/api/v1/alert-rules", editor, map[string]any{
		"name": "api errors", "services": []string{"api", "web"}, "level": "error", "level_and_above": true,
		"threshold": 5, "window": "10m", "match_text": "timeout", "exclude_text": "healthcheck",
		"send_logs": true, "max_log_lines": 20,
	})
	require.Equal(t, 201, rec.Code, rec.Body.String())
	rule := decodeBody[alertRuleView](t, rec.Body.Bytes())
	require.Equal(t, `sum(count_over_time({service=~"api|web", level=~"fatal|error"} |= "timeout" != "healthcheck" [10m]))`, rule.Query)
	require.Equal(t, "gte", rule.Comparator, "defaults to at least")
	require.Equal(t, []string{"api", "web"}, rule.Services)
	require.True(t, rule.SendLogs)
	require.Equal(t, 20, rule.MaxLogLines)

	// Editing rebuilds the query rather than keeping the stale one.
	rec = e.do("PUT", "/api/v1/alert-rules/"+rule.ID, editor, map[string]any{
		"name": "api errors", "services": []string{"billing"}, "level": "warning", "threshold": 1, "window": "5m",
	})
	require.Equal(t, 200, rec.Code, rec.Body.String())
	rule = decodeBody[alertRuleView](t, rec.Body.Bytes())
	require.Equal(t, `sum(count_over_time({service="billing", level="warning"} [5m]))`, rule.Query)
	require.False(t, rule.SendLogs)
	require.Equal(t, 50, rule.MaxLogLines, "default line cap")
	require.Equal(t, "", rule.MatchText, "omitted filters are cleared")

	// Invalid structured input is rejected.
	for name, body := range map[string]map[string]any{
		"bad level":      {"name": "x", "services": []string{"api"}, "level": "loud"},
		"too many lines": {"name": "x", "services": []string{"api"}, "max_log_lines": 5000},
		"bad window":     {"name": "x", "services": []string{"api"}, "window": "soon"},
	} {
		require.Equal(t, 400, e.do("POST", "/api/v1/alert-rules", editor, body).Code, name)
	}

	// Without a service a rule is a raw query as before, and needs one.
	require.Equal(t, 400, e.do("POST", "/api/v1/alert-rules", editor, map[string]any{"name": "raw", "comparator": "gt"}).Code)
	rec = e.do("POST", "/api/v1/alert-rules", editor, map[string]any{
		"name": "raw", "query": `count_over_time({service="x"}[5m])`, "comparator": "gt", "send_logs": true, "level": "error",
	})
	require.Equal(t, 201, rec.Code, rec.Body.String())
	raw := decodeBody[alertRuleView](t, rec.Body.Bytes())
	require.Equal(t, `count_over_time({service="x"}[5m])`, raw.Query)
	require.False(t, raw.SendLogs, "structured fields are ignored on a raw rule")
	require.Equal(t, "", raw.Level)
}
