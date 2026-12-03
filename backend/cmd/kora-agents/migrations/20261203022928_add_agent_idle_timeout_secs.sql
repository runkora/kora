-- +goose Up
-- +goose StatementBegin
-- The idle timeout, in seconds, an agent's runs take when a person or another agent starts them. NULL takes the install's manual timeout.
ALTER TABLE agent_types ADD COLUMN idle_timeout_secs INTEGER CHECK (idle_timeout_secs IS NULL OR idle_timeout_secs BETWEEN 1 AND 86400);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE agent_types DROP COLUMN idle_timeout_secs;
-- +goose StatementEnd
