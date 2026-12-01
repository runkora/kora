-- +goose Up
-- +goose StatementBegin
-- The provider of the integration whose sender started a run, for the message header
-- (docs/adr/2026-12-01-integration-account-links-and-run-attribution.md, section 8).
ALTER TABLE runs ADD COLUMN sender_provider TEXT;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE runs DROP COLUMN IF EXISTS sender_provider;
-- +goose StatementEnd
