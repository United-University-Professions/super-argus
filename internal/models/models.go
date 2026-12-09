// Package models holds GORM models. Schema is managed by goose migrations only.
package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Roles in ascending privilege order.
const (
	RoleViewer = "viewer"
	RoleEditor = "editor"
	RoleAdmin  = "admin"
)

// ValidRole reports whether r is a known role.
func ValidRole(r string) bool { return RoleRank(r) > 0 }

// RoleRank returns a comparable privilege level (0 for unknown).
func RoleRank(r string) int {
	switch r {
	case RoleViewer:
		return 1
	case RoleEditor:
		return 2
	case RoleAdmin:
		return 3
	}
	return 0
}

// User is a UI account.
type User struct {
	ID           string `gorm:"primaryKey"`
	Email        string
	PasswordHash string
	Role         string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// BeforeCreate assigns a UUID if none is set.
func (u *User) BeforeCreate(*gorm.DB) error {
	if u.ID == "" {
		u.ID = uuid.NewString()
	}
	return nil
}

// APIKey authenticates ingest clients. Only the hash is stored.
// Role is "" (ingest-only, the default for every key created before this
// field existed), "viewer", or "editor" -- never "admin": an API key can
// never be elevated to admin, so it can never reach a route gated on it
// (restarts, other API keys, the actions log).
type APIKey struct {
	ID            string `gorm:"primaryKey"`
	Name          string
	KeyHash       string
	KeyPrefix     string
	Label         string
	AllowedLabels string
	RateLimit     int
	Role          string
	LastUsedAt    *time.Time
	RevokedAt     *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// BeforeCreate assigns a UUID if none is set.
func (k *APIKey) BeforeCreate(*gorm.DB) error {
	if k.ID == "" {
		k.ID = uuid.NewString()
	}
	return nil
}

// Setting is a key/value runtime setting.
type Setting struct {
	Key       string `gorm:"primaryKey"`
	Value     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Stream is a unique label set. ID is a 63-bit hash of LabelsText.
type Stream struct {
	ID         uint64 `gorm:"primaryKey"`
	Labels     string
	LabelsText string
	APIKeyID   string `gorm:"column:api_key_id"`
	FirstSeen  time.Time
	LastSeen   time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// StreamLabel is one key/value pair of a stream, indexed for selector lookup.
type StreamLabel struct {
	StreamID  uint64 `gorm:"primaryKey;column:stream_id"`
	Key       string `gorm:"primaryKey"`
	Value     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Chunk is the index row for one chunk file. Timestamps are unix nanoseconds.
type Chunk struct {
	ID              string `gorm:"primaryKey"`
	StreamID        uint64 `gorm:"column:stream_id"`
	Path            string
	MinTS           int64 `gorm:"column:min_ts"`
	MaxTS           int64 `gorm:"column:max_ts"`
	LineCount       int
	BytesCompressed int64
	BytesRaw        int64
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// Panel types.
const (
	PanelLogs       = "logs"
	PanelTimeseries = "timeseries"
	PanelTopN       = "top_n"
	PanelStat       = "stat"
)

// SavedQuery is a named query a user can reuse.
type SavedQuery struct {
	ID           string `gorm:"primaryKey"`
	OwnerID      string `gorm:"column:owner_id"`
	Name         string
	Query        string
	DefaultRange string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// BeforeCreate assigns a UUID if none is set.
func (q *SavedQuery) BeforeCreate(*gorm.DB) error {
	if q.ID == "" {
		q.ID = uuid.NewString()
	}
	return nil
}

// Dashboard groups panels. Layout is client-defined JSON (grid sizes, ordering hints).
type Dashboard struct {
	ID          string `gorm:"primaryKey"`
	OwnerID     string `gorm:"column:owner_id"`
	Title       string
	Description string
	Layout      string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// BeforeCreate assigns a UUID if none is set.
func (d *Dashboard) BeforeCreate(*gorm.DB) error {
	if d.ID == "" {
		d.ID = uuid.NewString()
	}
	return nil
}

// Panel is one chart or log view on a dashboard.
type Panel struct {
	ID          string `gorm:"primaryKey"`
	DashboardID string `gorm:"column:dashboard_id"`
	Title       string
	Type        string
	Query       string
	Step        string
	Options     string
	Position    int
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// BeforeCreate assigns a UUID if none is set.
func (p *Panel) BeforeCreate(*gorm.DB) error {
	if p.ID == "" {
		p.ID = uuid.NewString()
	}
	return nil
}

// Alert states and event states.
const (
	AlertOK       = "ok"
	AlertPending  = "pending"
	AlertFiring   = "firing"
	AlertResolved = "resolved" // event state only
)

// NotificationChannel is a destination for alert notifications. Config is JSON;
// secrets inside it are encrypted by the notify package.
type NotificationChannel struct {
	ID        string `gorm:"primaryKey"`
	Name      string
	Type      string
	Config    string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// BeforeCreate assigns a UUID if none is set.
func (c *NotificationChannel) BeforeCreate(*gorm.DB) error {
	if c.ID == "" {
		c.ID = uuid.NewString()
	}
	return nil
}

// AlertRule fires when its metric query breaches Threshold for ForDuration.
// Window, ForDuration and Cooldown are duration strings (5m, 30s).
type AlertRule struct {
	ID               string `gorm:"primaryKey"`
	OwnerID          string `gorm:"column:owner_id"`
	Name             string
	Query            string
	Comparator       string
	Threshold        float64
	Window           string `gorm:"column:lookback"`
	ForDuration      string `gorm:"column:for_duration"`
	Cooldown         string
	Enabled          bool
	NotifyChannelIDs string `gorm:"column:notify_channel_ids"` // JSON array of channel ids
	// Structured rule: when Services is non-empty the server builds Query from these
	// fields. Level is a canonical level (fatal, error, warning, info); with
	// LevelAndAbove the rule counts that level and anything more severe.
	Services      string // JSON array of service names
	Level         string
	LevelAndAbove bool   `gorm:"column:level_and_above"`
	MatchText     string `gorm:"column:match_text"`
	ExcludeText   string `gorm:"column:exclude_text"`
	// SendLogs attaches up to MaxLogLines of the triggering lines to a firing notification.
	SendLogs    bool `gorm:"column:send_logs"`
	MaxLogLines int  `gorm:"column:max_log_lines"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// BeforeCreate assigns a UUID if none is set.
func (r *AlertRule) BeforeCreate(*gorm.DB) error {
	if r.ID == "" {
		r.ID = uuid.NewString()
	}
	return nil
}

// AlertState is the persisted evaluation state of a rule, so restarts do not re-fire.
type AlertState struct {
	RuleID         string `gorm:"primaryKey;column:rule_id"`
	State          string
	Since          time.Time
	LastEval       *time.Time `gorm:"column:last_eval"`
	LastValue      float64    `gorm:"column:last_value"`
	LastError      string     `gorm:"column:last_error"`
	Notified       bool
	LastNotifiedAt *time.Time `gorm:"column:last_notified_at"`
}

// AlertEvent records one state transition of a rule.
type AlertEvent struct {
	ID          string `gorm:"primaryKey"`
	RuleID      string `gorm:"column:rule_id"`
	State       string
	Value       float64
	At          time.Time
	Notified    bool
	NotifyError string `gorm:"column:notify_error"`
}

// BeforeCreate assigns a UUID if none is set.
func (e *AlertEvent) BeforeCreate(*gorm.DB) error {
	if e.ID == "" {
		e.ID = uuid.NewString()
	}
	return nil
}

// Liveness states for ServiceLiveness.State.
const (
	LivenessAlive   = "alive"
	LivenessDown    = "down"
	LivenessUnknown = "unknown"
)

// ServiceLiveness is the latest liveness report for one service, as reported
// by an agent's systemd or Kubernetes collector (distinct from "has logged
// recently" — see query.ServiceInfo.Active). One row per service; a newer
// report overwrites the older one, and the server itself flips State to
// LivenessUnknown once LastHeartbeat goes stale.
type ServiceLiveness struct {
	Service       string `gorm:"primaryKey"`
	Source        string
	State         string
	Detail        string
	LastHeartbeat time.Time `gorm:"column:last_heartbeat"`
	UpdatedAt     time.Time
}

// TableName overrides GORM's default pluralization ("service_livenesses").
func (ServiceLiveness) TableName() string { return "service_liveness" }

// Action kinds and statuses for the restart-action queue.
const (
	ActionSystemdRestart = "systemd_restart"
	ActionK8sRestart     = "k8s_restart"

	ActionPending   = "pending"
	ActionRunning   = "running"
	ActionSucceeded = "succeeded"
	ActionFailed    = "failed"
	ActionExpired   = "expired"
)

// Action is a requested service restart: the queue agents poll and the audit trail.
// Target is a JSON object of the stream labels (host, unit, namespace, pod...)
// that pick the agent and the thing to restart.
type Action struct {
	ID          string `gorm:"primaryKey"`
	Kind        string
	Service     string
	Target      string
	Status      string
	RequestedBy string
	RequestedAt time.Time
	ClaimedBy   string
	ClaimedAt   *time.Time
	FinishedAt  *time.Time
	Result      string
}

// BeforeCreate assigns a UUID if none is set.
func (a *Action) BeforeCreate(*gorm.DB) error {
	if a.ID == "" {
		a.ID = uuid.NewString()
	}
	return nil
}
