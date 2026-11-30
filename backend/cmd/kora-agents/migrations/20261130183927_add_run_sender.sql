-- +goose Up
-- +goose StatementBegin
-- Who caused the delivery that started a run
-- (docs/adr/2026-12-01-integration-account-links-and-run-attribution.md, section 8).
ALTER TABLE runs
    ADD COLUMN started_by_user_id TEXT,
    ADD COLUMN sender_external_id TEXT,
    ADD COLUMN sender_name TEXT,
    ADD COLUMN sender_match TEXT CHECK (sender_match IN ('link', 'email', 'none'));
CREATE INDEX idx_runs_tenant_started_by_user ON runs (tenant_id, started_by_user_id, created_at DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_runs_tenant_started_by_user;
ALTER TABLE runs
    DROP COLUMN IF EXISTS started_by_user_id,
    DROP COLUMN IF EXISTS sender_external_id,
    DROP COLUMN IF EXISTS sender_name,
    DROP COLUMN IF EXISTS sender_match;
-- +goose StatementEnd
