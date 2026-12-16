-- +goose Up
-- +goose StatementBegin
CREATE TABLE inference_commitment_balances (
    tenant_id TEXT NOT NULL,
    period DATE NOT NULL,
    committed_micros BIGINT NOT NULL CHECK (committed_micros >= 0),
    PRIMARY KEY (tenant_id, period)
);
CREATE TABLE inference_commitments (
    id UUID PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    period DATE NOT NULL,
    principal_id TEXT NOT NULL,
    provider TEXT NOT NULL,
    model_id TEXT NOT NULL,
    maximum_micros BIGINT NOT NULL CHECK (maximum_micros > 0),
    settled_micros BIGINT CHECK (settled_micros >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    FOREIGN KEY (tenant_id, period) REFERENCES inference_commitment_balances (tenant_id, period)
);
CREATE INDEX inference_commitments_pending ON inference_commitments (tenant_id, period)
    WHERE settled_micros IS NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE inference_commitments;
DROP TABLE inference_commitment_balances;
-- +goose StatementEnd
