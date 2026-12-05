-- +goose Up
INSERT INTO integration_account_links (tenant_id) VALUES ('seed');

-- +goose Down
