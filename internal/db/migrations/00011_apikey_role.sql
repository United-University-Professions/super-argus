-- +goose Up
-- "" keeps every existing key ingest-only, exactly as before. A key only
-- gains access to the editor/admin-gated management API when explicitly
-- created with role "viewer" or "editor" ("admin" is rejected in the Go
-- handler -- an API key can never be root).
ALTER TABLE api_keys ADD COLUMN role TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE api_keys DROP COLUMN role;
