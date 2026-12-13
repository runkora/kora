-- +goose Up
-- A tenant's skill bundles (docs/adr/2026-11-26-skill-bundles.md, Decision 1).
-- skills is an ordered list of {marketplace, path} keys. A crd row is projected
-- from a SkillBundle resource and refuses API writes.
CREATE TABLE skill_bundles (
    id                  UUID PRIMARY KEY,
    tenant_id           TEXT NOT NULL,
    slug                TEXT NOT NULL,
    name                TEXT NOT NULL,
    description         TEXT NOT NULL DEFAULT '',
    skills              JSONB NOT NULL,
    source              TEXT NOT NULL DEFAULT 'api' CHECK (source IN ('api', 'crd')),
    resource_uid        TEXT,
    resource_generation BIGINT NOT NULL DEFAULT 0,
    repository          TEXT,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, slug)
);

-- +goose Down
DROP TABLE IF EXISTS skill_bundles;
