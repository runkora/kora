-- +goose Up
-- +goose StatementBegin
CREATE TABLE integration_account_links (
    tenant_id TEXT NOT NULL,
    integration TEXT NOT NULL,
    integration_uid TEXT NOT NULL,
    provider TEXT NOT NULL,
    external_user_id TEXT NOT NULL,
    external_display_name TEXT DEFAULT '' NOT NULL,
    user_id TEXT NOT NULL,
    method TEXT NOT NULL CHECK (method IN ('link', 'email')),
    created_at TIMESTAMPTZ DEFAULT now() NOT NULL,
    updated_at TIMESTAMPTZ DEFAULT now() NOT NULL,
    CONSTRAINT integration_account_links_pkey PRIMARY KEY (tenant_id, integration, external_user_id),
    CONSTRAINT integration_account_links_user_key UNIQUE (tenant_id, integration, user_id)
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS integration_account_links;
-- +goose StatementEnd
