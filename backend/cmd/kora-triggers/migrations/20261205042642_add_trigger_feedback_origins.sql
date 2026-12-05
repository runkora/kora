-- +goose Up
-- +goose StatementBegin
-- The item a delivery came from, and the run state the writer sends to it
-- (docs/adr/2026-12-05-integration-feedback.md, section 2).
CREATE TABLE trigger_feedback_origins (
    id TEXT NOT NULL,
    tenant_id TEXT NOT NULL,
    delivery_id TEXT NOT NULL,
    integration TEXT NOT NULL,
    provider TEXT NOT NULL,
    kind TEXT NOT NULL,
    subject TEXT NOT NULL,
    origin JSONB NOT NULL,
    desired JSONB,
    reported JSONB,
    attempts INTEGER DEFAULT 0 NOT NULL,
    due_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ DEFAULT now() NOT NULL,
    updated_at TIMESTAMPTZ DEFAULT now() NOT NULL,
    CONSTRAINT trigger_feedback_origins_pkey PRIMARY KEY (id),
    CONSTRAINT trigger_feedback_origins_kind_check CHECK (kind IN ('check', 'reaction')),
    CONSTRAINT trigger_feedback_origins_delivery_id_fkey FOREIGN KEY (delivery_id) REFERENCES trigger_deliveries(id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX idx_trigger_feedback_origins_delivery ON trigger_feedback_origins (delivery_id);
CREATE INDEX idx_trigger_feedback_origins_subject ON trigger_feedback_origins (tenant_id, integration, subject);
CREATE INDEX idx_trigger_feedback_origins_due ON trigger_feedback_origins (due_at) WHERE due_at IS NOT NULL;

-- The seq of the last run event the feedback follower handled.
CREATE TABLE trigger_feedback_cursor (
    id BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
    last_seq BIGINT NOT NULL DEFAULT 0
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS trigger_feedback_cursor;
DROP TABLE IF EXISTS trigger_feedback_origins;
-- +goose StatementEnd
