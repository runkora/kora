-- +goose Up
-- +goose StatementBegin
-- One row per registering service and tenant. Every policy-service replica builds its bundles from this table.
CREATE TABLE policy_route_registrations (
    service TEXT NOT NULL,
    tenant_id TEXT DEFAULT '' NOT NULL,
    routes JSONB NOT NULL,
    scopes JSONB DEFAULT '[]'::jsonb NOT NULL,
    last_seen_at TIMESTAMPTZ DEFAULT now() NOT NULL,
    CONSTRAINT policy_route_registrations_pkey PRIMARY KEY (service, tenant_id)
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS policy_route_registrations;
-- +goose StatementEnd
