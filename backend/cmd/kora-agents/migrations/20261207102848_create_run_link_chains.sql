-- +goose Up
-- +goose StatementBegin
-- A link chain holds the runs that work on the same outside objects (docs/adr/2026-12-07-run-linking.md).
-- A chain merged into another keeps its row and points at the chain it joined.
CREATE TABLE run_link_chains (
    id UUID PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    merged_into UUID REFERENCES run_link_chains(id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- The link chain a run belongs to. NULL until the run shares an object with another run.
ALTER TABLE runs ADD COLUMN link_chain_id UUID REFERENCES run_link_chains(id);

CREATE INDEX idx_runs_tenant_link_chain ON runs (tenant_id, link_chain_id) WHERE link_chain_id IS NOT NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_runs_tenant_link_chain;
ALTER TABLE runs DROP COLUMN link_chain_id;
DROP TABLE run_link_chains;
-- +goose StatementEnd
