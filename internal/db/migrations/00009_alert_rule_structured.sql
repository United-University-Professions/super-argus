-- +goose Up
-- Structured ("simple") alert rules: one or more services, a log level and optional line
-- filters from which the server builds the query. A rule with an empty
-- service list is a raw-query rule, exactly as before. send_logs attaches the
-- triggering log lines to the notification.
-- services is a JSON array of service names.
ALTER TABLE alert_rules ADD COLUMN services TEXT NOT NULL DEFAULT '[]';
ALTER TABLE alert_rules ADD COLUMN level TEXT NOT NULL DEFAULT '';
ALTER TABLE alert_rules ADD COLUMN level_and_above BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE alert_rules ADD COLUMN match_text TEXT NOT NULL DEFAULT '';
ALTER TABLE alert_rules ADD COLUMN exclude_text TEXT NOT NULL DEFAULT '';
ALTER TABLE alert_rules ADD COLUMN send_logs BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE alert_rules ADD COLUMN max_log_lines INTEGER NOT NULL DEFAULT 50;
-- Severity is gone: the log level a rule counts says what it is about.
ALTER TABLE alert_rules DROP COLUMN severity;

-- +goose Down
ALTER TABLE alert_rules ADD COLUMN severity TEXT NOT NULL DEFAULT 'warning';
ALTER TABLE alert_rules DROP COLUMN max_log_lines;
ALTER TABLE alert_rules DROP COLUMN send_logs;
ALTER TABLE alert_rules DROP COLUMN exclude_text;
ALTER TABLE alert_rules DROP COLUMN match_text;
ALTER TABLE alert_rules DROP COLUMN level_and_above;
ALTER TABLE alert_rules DROP COLUMN level;
ALTER TABLE alert_rules DROP COLUMN services;
