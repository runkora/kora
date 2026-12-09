-- +goose Up
-- The skill bundles assigned to each agent, by bundle slug
-- (docs/adr/2026-11-26-skill-bundles.md, Decision 3). Bundles live in
-- skills-service, so the slug has no foreign key.
CREATE TABLE agent_bundles (
    agent_type_id TEXT NOT NULL,
    bundle_slug   TEXT NOT NULL,
    CONSTRAINT agent_bundles_pkey PRIMARY KEY (agent_type_id, bundle_slug),
    CONSTRAINT agent_bundles_agent_type_id_fkey FOREIGN KEY (agent_type_id) REFERENCES agent_types(id) ON DELETE CASCADE
);
CREATE INDEX idx_agent_bundles_slug ON agent_bundles (bundle_slug);

-- +goose Down
DROP TABLE IF EXISTS agent_bundles;
