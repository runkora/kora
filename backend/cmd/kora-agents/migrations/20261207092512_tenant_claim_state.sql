-- +goose Up
-- +goose StatementBegin
-- The virtual time of each tenant in the weighted fair run claim. Every run a tenant has claimed advances
-- its vtime by a stride that shrinks as its weight grows, and the claim takes the runs of the tenants with
-- the lowest vtime first. The state is runtime bookkeeping, not configuration: weights come from the
-- tenant registry on every claim.
CREATE TABLE tenant_claim_state (
    tenant_id  TEXT PRIMARY KEY,
    vtime      BIGINT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Serves the per-tenant count of live runs that the concurrent run limit reads at claim and at placement.
-- idx_runs_tenant_id leads with the tenant but carries no state, so a count by state would visit the heap
-- row of every run the tenant ever created. This index holds only the runs that hold a pod, which is the
-- set liveRunSQLList builds, and stays small. The claim counts only match this index while the predicate
-- below lists the same states, and TestLiveRunStatesMatchTenantLiveIndex fails when they differ.
CREATE INDEX idx_runs_tenant_live ON runs (tenant_id) WHERE state IN ('starting', 'active', 'idle', 'completing');
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX idx_runs_tenant_live;
DROP TABLE tenant_claim_state;
-- +goose StatementEnd
