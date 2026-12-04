-- +goose Up
-- +goose StatementBegin
-- An agent whose provisioning fails stays visible with state failed and the error, until it is deleted.
ALTER TABLE agent_types ADD COLUMN provision_error TEXT;
ALTER TABLE agent_types DROP CONSTRAINT agent_types_state_check;
ALTER TABLE agent_types ADD CONSTRAINT agent_types_state_check
  CHECK (state IN ('provisioning', 'active', 'failed', 'deleting', 'deleted'));
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
UPDATE agent_types SET state = 'deleted', deleted_at = COALESCE(deleted_at, now()) WHERE state = 'failed';
ALTER TABLE agent_types DROP CONSTRAINT agent_types_state_check;
ALTER TABLE agent_types ADD CONSTRAINT agent_types_state_check
  CHECK (state IN ('provisioning', 'active', 'deleting', 'deleted'));
ALTER TABLE agent_types DROP COLUMN provision_error;
-- +goose StatementEnd
