-- +goose Up
-- +goose StatementBegin
-- The idle timeout, in seconds, the trigger that started a run asked for. NULL takes the install's trigger timeout.
ALTER TABLE runs ADD COLUMN trigger_idle_timeout_secs INTEGER;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE runs DROP COLUMN trigger_idle_timeout_secs;
-- +goose StatementEnd
