package ruler

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/cragone/Super-Argus/internal/level"
	"github.com/cragone/Super-Argus/internal/models"
)

// Limits on the structured-rule fields.
const (
	DefaultLogLines = 50
	MaxLogLines     = 200
	maxFilterText   = 200
	maxServiceName  = 200
	maxServices     = 50
)

// Simple reports whether the rule is built from structured fields (a service,
// optional level and line filters) rather than a hand-written query.
func Simple(r *models.AlertRule) bool { return len(ServiceList(r)) > 0 }

// ServiceList returns the services a simple rule watches (stored as a JSON array).
func ServiceList(r *models.AlertRule) []string {
	var l []string
	_ = json.Unmarshal([]byte(r.Services), &l)
	return l
}

// SetServices stores the services (deduplicated, blanks dropped) on the rule.
func SetServices(r *models.AlertRule, names []string) {
	l := []string{}
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" && !slices.Contains(l, n) {
			l = append(l, n)
		}
	}
	b, _ := json.Marshal(l)
	r.Services = string(b)
}

// matchedLevels returns the canonical levels a rule counts: nothing (any
// level) when no level is set, just Level, or Level and everything more severe.
// "unknown" has no severity order, so it only ever matches itself.
func matchedLevels(r *models.AlertRule) []string {
	if r.Level == "" {
		return nil
	}
	if !r.LevelAndAbove || r.Level == level.Unknown {
		return []string{r.Level}
	}
	i := slices.Index(level.All, r.Level)
	return slices.Clone(level.All[:i+1])
}

// ValidateSimple checks the structured fields of a simple rule.
func ValidateSimple(r *models.AlertRule) error {
	l := ServiceList(r)
	if len(l) > maxServices {
		return fmt.Errorf("at most %d services", maxServices)
	}
	for _, s := range l {
		if len(s) > maxServiceName {
			return errors.New("service name is too long")
		}
	}
	if r.Level != "" && !slices.Contains(level.All, r.Level) {
		return fmt.Errorf("level must be one of %s", strings.Join(level.All, ", "))
	}
	if len(r.MatchText) > maxFilterText || len(r.ExcludeText) > maxFilterText {
		return fmt.Errorf("include and exclude text are limited to %d characters", maxFilterText)
	}
	if r.MaxLogLines < 1 || r.MaxLogLines > MaxLogLines {
		return fmt.Errorf("max_log_lines must be between 1 and %d", MaxLogLines)
	}
	return nil
}

// Selector builds the log selector for a simple rule, for example
//
//	{service="api", level=~"fatal|error"} |= "timeout" != "healthcheck"
//
// It is the query used both to count lines and to fetch the lines that caused
// an alert. The level is the server-assigned `level` stream label.
func Selector(r *models.AlertRule) string {
	var b strings.Builder
	if l := ServiceList(r); len(l) == 1 {
		b.WriteString("{service=" + strconv.Quote(l[0]))
	} else {
		quoted := make([]string, len(l))
		for i, s := range l {
			quoted[i] = regexp.QuoteMeta(s)
		}
		b.WriteString("{service=~" + strconv.Quote(strings.Join(quoted, "|")))
	}
	switch lv := matchedLevels(r); len(lv) {
	case 0:
	case 1:
		b.WriteString(", " + level.Label + "=" + strconv.Quote(lv[0]))
	default:
		b.WriteString(", " + level.Label + "=~" + strconv.Quote(strings.Join(lv, "|")))
	}
	b.WriteString("}")
	if r.MatchText != "" {
		b.WriteString(" |= " + strconv.Quote(r.MatchText))
	}
	if r.ExcludeText != "" {
		b.WriteString(" != " + strconv.Quote(r.ExcludeText))
	}
	return b.String()
}

// BuildQuery returns the metric query for a simple rule: the number of
// matching lines in the rule's window, summed across every stream of the
// service so a service spread over several hosts is counted as one.
func BuildQuery(r *models.AlertRule) string {
	return "sum(count_over_time(" + Selector(r) + " [" + r.Window + "]))"
}

// LevelLabel describes the level filter for a notification: "error",
// "error and above", or "" when the rule counts every level.
func LevelLabel(r *models.AlertRule) string {
	switch {
	case r.Level == "":
		return ""
	case r.LevelAndAbove && r.Level != level.Unknown && r.Level != level.Fatal:
		return r.Level + " and above"
	}
	return r.Level
}
