-- +goose Up
-- +goose StatementBegin
-- How long a run this trigger starts may stay idle, in seconds. NULL takes the install's agents.idleTimeout.triggerSecs.
ALTER TABLE triggers ADD COLUMN idle_timeout_secs INTEGER CHECK (idle_timeout_secs >= 1);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE triggers DROP COLUMN idle_timeout_secs;
-- +goose StatementEnd
