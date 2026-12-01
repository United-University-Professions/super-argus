-- +goose Up
-- Structured ("simple") alert rules: a service, a log level and optional line
-- filters from which the server builds the query. A rule with an empty
-- service is a raw-query rule, exactly as before. send_logs attaches the
-- triggering log lines to the notification.
ALTER TABLE alert_rules ADD COLUMN service TEXT NOT NULL DEFAULT '';
ALTER TABLE alert_rules ADD COLUMN level TEXT NOT NULL DEFAULT '';
ALTER TABLE alert_rules ADD COLUMN level_and_above BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE alert_rules ADD COLUMN match_text TEXT NOT NULL DEFAULT '';
ALTER TABLE alert_rules ADD COLUMN exclude_text TEXT NOT NULL DEFAULT '';
ALTER TABLE alert_rules ADD COLUMN send_logs BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE alert_rules ADD COLUMN max_log_lines INTEGER NOT NULL DEFAULT 50;

-- +goose Down
ALTER TABLE alert_rules DROP COLUMN max_log_lines;
ALTER TABLE alert_rules DROP COLUMN send_logs;
ALTER TABLE alert_rules DROP COLUMN exclude_text;
ALTER TABLE alert_rules DROP COLUMN match_text;
ALTER TABLE alert_rules DROP COLUMN level_and_above;
ALTER TABLE alert_rules DROP COLUMN level;
ALTER TABLE alert_rules DROP COLUMN service;
