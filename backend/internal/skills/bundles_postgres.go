package skills

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

const bundleColumns = `id, tenant_id, slug, name, description, skills, source, COALESCE(resource_uid, ''), resource_generation, COALESCE(repository, ''), created_at, updated_at`

// BundlePostgres stores skill bundles in skill_bundles. Every write records
// its event in the same transaction.
type BundlePostgres struct {
	pool *storage.Pool
}

// NewBundlePostgres returns the bundle repository on pool.
func NewBundlePostgres(pool *storage.Pool) *BundlePostgres {
	return &BundlePostgres{pool: pool}
}

// ListBundles returns the tenant's bundles in slug order.
func (r *BundlePostgres) ListBundles(ctx context.Context, tenantID string) ([]Bundle, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+bundleColumns+` FROM skill_bundles WHERE tenant_id = $1 ORDER BY slug`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("query skill bundles: %w", err)
	}
	defer rows.Close()
	out := []Bundle{}
	for rows.Next() {
		b, err := scanBundle(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read skill bundles: %w", err)
	}
	return out, nil
}

// GetBundle returns the tenant's bundle with slug, or ErrBundleNotFound.
func (r *BundlePostgres) GetBundle(ctx context.Context, tenantID, slug string) (*Bundle, error) {
	return r.get(ctx, tenantID, slug, false)
}

// get reads one bundle, locked for the transaction with forUpdate.
func (r *BundlePostgres) get(ctx context.Context, tenantID, slug string, forUpdate bool) (*Bundle, error) {
	query := `SELECT ` + bundleColumns + ` FROM skill_bundles WHERE tenant_id = $1 AND slug = $2`
	if forUpdate {
		query += ` FOR UPDATE`
	}
	b, err := scanBundle(r.pool.QueryRow(ctx, query, tenantID, slug))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrBundleNotFound
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// CreateBundle stores an API bundle. A taken slug returns ErrBundleExists.
func (r *BundlePostgres) CreateBundle(ctx context.Context, b Bundle) (*Bundle, error) {
	skills, encErr := json.Marshal(b.Skills)
	if encErr != nil {
		return nil, fmt.Errorf("encode bundle skills: %w", encErr)
	}
	var out *Bundle
	err := storage.WithTransaction(ctx, r.pool, func(ctx context.Context, _ pgx.Tx) error {
		// A taken slug inserts nothing, which leaves an enclosing transaction usable.
		created, err := scanBundle(r.pool.QueryRow(ctx, `
			INSERT INTO skill_bundles (id, tenant_id, slug, name, description, skills, source)
			VALUES ($1, $2, $3, $4, $5, $6, 'api')
			ON CONFLICT (tenant_id, slug) DO NOTHING
			RETURNING `+bundleColumns,
			uuid.NewString(), b.TenantID, b.Slug, b.Name, b.Description, skills))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBundleExists
		}
		if err != nil {
			return err
		}
		out = &created
		return events.Publish(ctx, r.pool, bundleEvent(events.SkillBundleCreated, created, nil))
	})
	return out, err
}

// UpdateBundle locks an API bundle, lets apply change its name, description and
// skills, and writes them. An apply error aborts the write. A declared bundle
// returns declarative.ErrManagedByResource.
func (r *BundlePostgres) UpdateBundle(ctx context.Context, tenantID, slug string, apply func(*Bundle) error) (*Bundle, error) {
	var out *Bundle
	err := storage.WithTransaction(ctx, r.pool, func(ctx context.Context, _ pgx.Tx) error {
		before, err := r.get(ctx, tenantID, slug, true)
		if err != nil {
			return err
		}
		if before.Source != declarative.SourceAPI {
			return declarative.ErrManagedByResource
		}
		b := *before
		b.Skills = slices.Clone(before.Skills)
		if err = apply(&b); err != nil {
			return err
		}
		skills, err := json.Marshal(b.Skills)
		if err != nil {
			return fmt.Errorf("encode bundle skills: %w", err)
		}
		updated, err := scanBundle(r.pool.QueryRow(ctx, `
			UPDATE skill_bundles SET name = $2, description = $3, skills = $4, updated_at = now()
			WHERE id = $1 RETURNING `+bundleColumns,
			before.ID, b.Name, b.Description, skills))
		if err != nil {
			return err
		}
		out = &updated
		return publishUpdate(ctx, r.pool, *before, updated)
	})
	return out, err
}

// DeleteBundle deletes an API bundle. A declared bundle returns
// declarative.ErrManagedByResource.
func (r *BundlePostgres) DeleteBundle(ctx context.Context, tenantID, slug string) error {
	return r.delete(ctx, tenantID, slug, declarative.SourceAPI)
}

// DeleteDeclaredBundle deletes a declared bundle. A missing bundle, or one
// built through the API, is left alone.
func (r *BundlePostgres) DeleteDeclaredBundle(ctx context.Context, tenantID, slug string) error {
	err := r.delete(ctx, tenantID, slug, declarative.SourceCRD)
	if errors.Is(err, ErrBundleNotFound) || errors.Is(err, declarative.ErrManagedByResource) {
		return nil
	}
	return err
}

// delete deletes the bundle when its source is source.
func (r *BundlePostgres) delete(ctx context.Context, tenantID, slug, source string) error {
	return storage.WithTransaction(ctx, r.pool, func(ctx context.Context, _ pgx.Tx) error {
		before, err := r.get(ctx, tenantID, slug, true)
		if err != nil {
			return err
		}
		if before.Source != source {
			return declarative.ErrManagedByResource
		}
		if _, err := r.pool.Exec(ctx, `DELETE FROM skill_bundles WHERE id = $1`, before.ID); err != nil {
			return fmt.Errorf("delete skill bundle: %w", err)
		}
		return events.Publish(ctx, r.pool, bundleEvent(events.SkillBundleDeleted, *before, nil))
	})
}

// PutDeclaredBundle upserts a declared bundle by tenant and slug. It returns
// nil when an API bundle holds the slug.
func (r *BundlePostgres) PutDeclaredBundle(ctx context.Context, b Bundle) (*Bundle, error) {
	skills, encErr := json.Marshal(b.Skills)
	if encErr != nil {
		return nil, fmt.Errorf("encode bundle skills: %w", encErr)
	}
	var out *Bundle
	err := storage.WithTransaction(ctx, r.pool, func(ctx context.Context, _ pgx.Tx) error {
		before, err := r.get(ctx, b.TenantID, b.Slug, true)
		if err != nil && !errors.Is(err, ErrBundleNotFound) {
			return err
		}
		if before != nil && before.Source != declarative.SourceCRD {
			return nil
		}
		// A concurrent API create of the slug updates nothing here and leaves out nil.
		put, err := scanBundle(r.pool.QueryRow(ctx, `
			INSERT INTO skill_bundles (id, tenant_id, slug, name, description, skills, source, resource_uid, resource_generation, repository)
			VALUES ($1, $2, $3, $4, $5, $6, 'crd', $7, $8, NULLIF($9, ''))
			ON CONFLICT (tenant_id, slug) DO UPDATE SET
				name = EXCLUDED.name, description = EXCLUDED.description, skills = EXCLUDED.skills,
				resource_uid = EXCLUDED.resource_uid, resource_generation = EXCLUDED.resource_generation,
				repository = EXCLUDED.repository, updated_at = now()
			WHERE skill_bundles.source = 'crd'
			RETURNING `+bundleColumns,
			uuid.NewString(), b.TenantID, b.Slug, b.Name, b.Description, skills, b.ResourceUID, b.ResourceGeneration, b.Repository))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		out = &put
		if before == nil {
			return events.Publish(ctx, r.pool, bundleEvent(events.SkillBundleCreated, put, nil))
		}
		return publishUpdate(ctx, r.pool, *before, put)
	})
	return out, err
}

// ListDeclaredBundles returns the slug and resource UID of the tenant's declared bundles.
func (r *BundlePostgres) ListDeclaredBundles(ctx context.Context, tenantID string) ([]declarative.Declared, error) {
	rows, err := r.pool.Query(ctx, `SELECT slug, resource_uid FROM skill_bundles WHERE tenant_id = $1 AND source = 'crd' ORDER BY slug`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("query declared skill bundles: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[declarative.Declared])
	if err != nil {
		return nil, fmt.Errorf("read declared skill bundles: %w", err)
	}
	return out, nil
}

// BundledPaths returns the paths the tenant's bundles reference in marketplace.
func (r *BundlePostgres) BundledPaths(ctx context.Context, tenantID, marketplace string) ([]string, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT DISTINCT s->>'path' FROM skill_bundles b, jsonb_array_elements(b.skills) s
		WHERE b.tenant_id = $1 AND s->>'marketplace' = $2 ORDER BY 1`, tenantID, marketplace)
	if err != nil {
		return nil, fmt.Errorf("query bundled skill paths: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("read bundled skill paths: %w", err)
	}
	return out, nil
}

// BundleSlugs returns the slugs of the tenant's bundles in order.
func (r *BundlePostgres) BundleSlugs(ctx context.Context, tenantID string) ([]string, error) {
	rows, err := r.pool.Query(ctx, `SELECT slug FROM skill_bundles WHERE tenant_id = $1 ORDER BY slug`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("query skill bundle slugs: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("read skill bundle slugs: %w", err)
	}
	return out, nil
}

// publishUpdate records an updated event when a payload field changed.
func publishUpdate(ctx context.Context, pool *storage.Pool, before, after Bundle) error {
	changed := events.Changed(bundleEntity(before), bundleEntity(after))
	if len(changed) == 0 {
		return nil
	}
	return events.Publish(ctx, pool, bundleEvent(events.SkillBundleUpdated, after, changed))
}

func bundleEvent(t events.Type, b Bundle, changed []string) events.Event {
	return events.Event{Type: t, Tenant: b.TenantID, Subject: "bundles/" + b.Slug, Entity: bundleEntity(b), Changed: changed}
}

func bundleEntity(b Bundle) events.SkillBundlePayload {
	skills := make([]events.SkillBundleSkill, len(b.Skills))
	for i, s := range b.Skills {
		skills[i] = events.SkillBundleSkill{Marketplace: s.Marketplace, Path: s.Path}
	}
	return events.SkillBundlePayload{
		ID: b.ID, Slug: b.Slug, Name: b.Name, Description: b.Description, Skills: skills,
		Source: b.Source, Repository: b.Repository,
	}
}

func scanBundle(row pgx.Row) (Bundle, error) {
	var b Bundle
	var skills []byte
	err := row.Scan(&b.ID, &b.TenantID, &b.Slug, &b.Name, &b.Description, &skills, &b.Source,
		&b.ResourceUID, &b.ResourceGeneration, &b.Repository, &b.CreatedAt, &b.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return b, err
		}
		return b, fmt.Errorf("scan skill bundle: %w", err)
	}
	if err := json.Unmarshal(skills, &b.Skills); err != nil {
		return b, fmt.Errorf("decode skill bundle skills: %w", err)
	}
	return b, nil
}
