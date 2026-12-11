-- +goose Up
-- +goose StatementBegin
-- Serves the count of a limited tenant's claimed runs that are still pending. The claim reads it in its
-- flight count and the stale run reaper reads it in its held count. idx_runs_tenant_live does not hold these
-- rows, and idx_runs_pending is keyed by created_at, so without this index each count reads every pending
-- run of every tenant and discards the ones it does not want. The index holds only the claimed runs that
-- have not been placed yet, a handful per replica, and stays small.
CREATE INDEX idx_runs_tenant_claimed ON runs (tenant_id) WHERE state = 'pending' AND claimed_at IS NOT NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX idx_runs_tenant_claimed;
-- +goose StatementEnd
