-- +goose Up
-- +goose StatementBegin
-- The outside objects each run holds, by tenant-wide key (docs/adr/2026-12-07-run-linking.md).
-- Rows outlive the 50-source cap on runs.sources. origin is direct, observed or inferred.
CREATE TABLE run_objects (
    tenant_id TEXT NOT NULL,
    object_key TEXT NOT NULL,
    run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    provider TEXT NOT NULL,
    kind TEXT NOT NULL,
    ref TEXT,
    linkable BOOLEAN NOT NULL,
    origin TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, object_key, run_id)
);

-- Serves the lookup of an inferred reference, such as a Jira key, among the objects a tenant holds.
CREATE INDEX idx_run_objects_ref ON run_objects (tenant_id, provider, ref) WHERE ref IS NOT NULL;
CREATE INDEX idx_run_objects_run ON run_objects (run_id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE run_objects;
-- +goose StatementEnd
