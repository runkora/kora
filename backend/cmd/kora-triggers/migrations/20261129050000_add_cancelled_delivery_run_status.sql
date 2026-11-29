-- +goose Up
-- +goose StatementBegin
ALTER TABLE trigger_delivery_runs DROP CONSTRAINT trigger_delivery_runs_status_check;
ALTER TABLE trigger_delivery_runs ADD CONSTRAINT trigger_delivery_runs_status_check
    CHECK (status IN ('dispatched', 'joined', 'unrouted', 'failed', 'filtered', 'denied', 'superseded', 'dropped', 'paused', 'cancelled'));
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE trigger_delivery_runs DROP CONSTRAINT trigger_delivery_runs_status_check;
ALTER TABLE trigger_delivery_runs ADD CONSTRAINT trigger_delivery_runs_status_check
    CHECK (status IN ('dispatched', 'joined', 'unrouted', 'failed', 'filtered', 'denied', 'superseded', 'dropped', 'paused')) NOT VALID;
-- +goose StatementEnd
