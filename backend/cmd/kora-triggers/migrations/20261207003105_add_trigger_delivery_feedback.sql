-- +goose Up
-- +goose StatementBegin
-- The item a delivery came from, the state its integration keeps there, the
-- runs the delivery started or joined, and when the writer renders it next
-- (docs/adr/2026-12-05-integration-feedback.md).
ALTER TABLE trigger_deliveries ADD COLUMN feedback JSONB;
ALTER TABLE trigger_deliveries ADD COLUMN feedback_due_at TIMESTAMPTZ;

CREATE INDEX idx_trigger_deliveries_feedback_due ON trigger_deliveries (feedback_due_at) WHERE feedback_due_at IS NOT NULL;
-- A newer origin of a supersede group marks the older ones.
CREATE INDEX idx_trigger_deliveries_feedback_supersede ON trigger_deliveries (tenant_id, (feedback->>'supersede')) WHERE feedback ? 'supersede';
-- Each run event looks up the deliveries that started or joined its run.
CREATE INDEX idx_trigger_delivery_runs_run ON trigger_delivery_runs (run_id) WHERE run_id IS NOT NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_trigger_delivery_runs_run;
DROP INDEX IF EXISTS idx_trigger_deliveries_feedback_supersede;
DROP INDEX IF EXISTS idx_trigger_deliveries_feedback_due;
ALTER TABLE trigger_deliveries DROP COLUMN IF EXISTS feedback_due_at;
ALTER TABLE trigger_deliveries DROP COLUMN IF EXISTS feedback;
-- +goose StatementEnd
