-- +goose Up
-- +goose StatementBegin
-- Each bundle contributes one row per member. Empty bundles keep an empty Marketplace and path.
CREATE TABLE run_skill_attachments (
    run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    bundle_slug TEXT NOT NULL,
    bundle_name TEXT NOT NULL,
    marketplace TEXT NOT NULL,
    path TEXT NOT NULL,
    name TEXT NOT NULL,
    commit_sha TEXT NOT NULL,
    delivered BOOLEAN NOT NULL
);

-- Even undeliverable references can have paths larger than a B-tree entry.
-- Keep the full value for exact comparisons and bound the index keys.
CREATE UNIQUE INDEX idx_run_skill_attachments_member ON run_skill_attachments (run_id, bundle_slug, marketplace, md5(path));
CREATE INDEX idx_run_skill_attachments_bundle ON run_skill_attachments (bundle_slug, run_id);
CREATE INDEX idx_run_skill_attachments_skill ON run_skill_attachments (marketplace, md5(path), run_id);

-- A repeated event has a fresh sequence number and the same tool call identity.
CREATE TABLE run_skill_invocations (
    run_id TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    parent_tool_use_id TEXT NOT NULL,
    tool_use_id TEXT NOT NULL,
    marketplace TEXT NOT NULL,
    path TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    harness TEXT NOT NULL,
    kind TEXT NOT NULL,
    sequence_no BIGINT NOT NULL,
    PRIMARY KEY (run_id, parent_tool_use_id, tool_use_id)
);

CREATE INDEX idx_run_skill_invocations_skill ON run_skill_invocations (run_id, marketplace, md5(path));
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE run_skill_invocations;
DROP TABLE run_skill_attachments;
-- +goose StatementEnd
