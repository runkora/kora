-- +goose Up
-- +goose StatementBegin
ALTER TABLE policy_role_scopes ADD COLUMN description VARCHAR(500) NOT NULL DEFAULT '';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE policy_role_scopes DROP COLUMN description;
-- +goose StatementEnd
