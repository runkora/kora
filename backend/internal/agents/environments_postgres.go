package agents

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

// ── Environments ────────────────────────────────────────────────────────────

// name holds the slug and display_name the name for people.
const environmentColumns = `id, tenant_id, name, display_name, description, sandbox_image, cpu, memory, disk, egress_hosts, connectors, source, COALESCE(resource_uid, ''), resource_generation, COALESCE(repository, ''), created_at, updated_at`

func (r *PostgresRepository) CreateEnvironment(ctx context.Context, env Environment) error {
	if env.ID == "" {
		env.ID = uuid.NewString()
	}
	now := time.Now().UTC()
	connectorsJSON, err := marshalConnectors(env.Connectors)
	if err != nil {
		return err
	}
	return storage.WithTransaction(ctx, r.pool, func(ctx context.Context, _ pgx.Tx) error {
		_, err := r.pool.Exec(ctx, `
			INSERT INTO environments (id, tenant_id, name, display_name, description, sandbox_image, cpu, memory, disk, egress_hosts, connectors, source, resource_uid, resource_generation, repository, created_at, updated_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::jsonb,$12,NULLIF($13, ''),$14,NULLIF($15, ''),$16,$17)`,
			env.ID, env.TenantID, env.Slug, env.Name, env.Description, env.SandboxImage,
			env.Size.CPU, env.Size.Memory, env.Size.Disk, env.EgressHosts, connectorsJSON, cmp.Or(env.Source, declarative.SourceAPI), env.ResourceUID, env.ResourceGeneration, env.Repository, now, now,
		)
		if err != nil {
			if isUniqueViolation(err) {
				return ErrEnvironmentSlugTaken
			}
			return fmt.Errorf("insert environment: %w", err)
		}
		created, err := r.GetEnvironment(ctx, env.TenantID, env.ID)
		if err != nil {
			return err
		}
		return events.Publish(ctx, r.pool, environmentEvent(events.EnvironmentCreated, *created, nil))
	})
}

func (r *PostgresRepository) GetEnvironment(ctx context.Context, tenantID, id string) (*Environment, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+environmentColumns+` FROM environments WHERE tenant_id = $1 AND id = $2`, tenantID, id)
	return scanEnvironment(row)
}

// GetEnvironmentBySlug returns a tenant's environment by slug.
func (r *PostgresRepository) GetEnvironmentBySlug(ctx context.Context, tenantID, slug string) (*Environment, error) {
	row := r.pool.QueryRow(ctx, `SELECT `+environmentColumns+` FROM environments WHERE tenant_id = $1 AND name = $2`, tenantID, slug)
	return scanEnvironment(row)
}

// ListDeclaredEnvironments returns the slug and resource UID of a tenant's environments projected from resources.
func (r *PostgresRepository) ListDeclaredEnvironments(ctx context.Context, tenantID string) ([]declarative.Declared, error) {
	return r.listDeclared(ctx, `SELECT name, resource_uid FROM environments WHERE tenant_id = $1 AND source = 'crd' ORDER BY name`, tenantID)
}

// listDeclared runs a query selecting a name and a resource UID.
func (r *PostgresRepository) listDeclared(ctx context.Context, query, tenantID string) ([]declarative.Declared, error) {
	rows, err := r.pool.Query(ctx, query, tenantID)
	if err != nil {
		return nil, fmt.Errorf("query declared rows: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[declarative.Declared])
}

func (r *PostgresRepository) ListEnvironments(ctx context.Context, tenantID string) ([]Environment, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+environmentColumns+` FROM environments WHERE tenant_id = $1 ORDER BY name`, tenantID)
	if err != nil {
		return nil, fmt.Errorf("query environments: %w", err)
	}
	defer rows.Close()

	var out []Environment
	for rows.Next() {
		e, err := scanEnvironment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

// ListEnvironmentsByIDs returns a tenant's environments with the given IDs, in
// the order of ids. An ID the tenant has no environment for is left out.
func (r *PostgresRepository) ListEnvironmentsByIDs(ctx context.Context, tenantID string, ids []string) ([]Environment, error) {
	if len(ids) == 0 {
		return []Environment{}, nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT `+environmentColumns+` FROM environments
		WHERE tenant_id = $1 AND id = ANY($2)
		ORDER BY array_position($2, id)`, tenantID, ids)
	if err != nil {
		return nil, fmt.Errorf("query environments by id: %w", err)
	}
	defer rows.Close()

	out := []Environment{}
	for rows.Next() {
		e, err := scanEnvironment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, rows.Err()
}

func (r *PostgresRepository) UpdateEnvironment(ctx context.Context, env Environment) error {
	connectorsJSON, err := marshalConnectors(env.Connectors)
	if err != nil {
		return err
	}
	return storage.WithTransaction(ctx, r.pool, func(ctx context.Context, _ pgx.Tx) error {
		before, err := scanEnvironment(r.pool.QueryRow(ctx, `SELECT `+environmentColumns+` FROM environments WHERE tenant_id = $1 AND id = $2 FOR UPDATE`, env.TenantID, env.ID))
		if err != nil {
			return err
		}
		if _, err = r.pool.Exec(ctx, `
			UPDATE environments
			SET display_name=$1, description=$2, sandbox_image=$3, cpu=$4, memory=$5, disk=$6, egress_hosts=$7, connectors=$8::jsonb, updated_at=$9, resource_uid=NULLIF($12, ''), resource_generation=$13, repository=NULLIF($14, '')
			WHERE tenant_id=$10 AND id=$11`,
			env.Name, env.Description, env.SandboxImage, env.Size.CPU, env.Size.Memory, env.Size.Disk,
			env.EgressHosts, connectorsJSON, time.Now().UTC(), env.TenantID, env.ID, env.ResourceUID, env.ResourceGeneration, env.Repository,
		); err != nil {
			return fmt.Errorf("update environment: %w", err)
		}
		after, err := r.GetEnvironment(ctx, env.TenantID, env.ID)
		if err != nil {
			return err
		}
		changed := events.Changed(newEnvironmentFields(*before), newEnvironmentFields(*after))
		if len(changed) == 0 {
			return nil
		}
		return events.Publish(ctx, r.pool, environmentEvent(events.EnvironmentUpdated, *after, changed))
	})
}

// DeleteEnvironment refuses an environment an agent has attached.
func (r *PostgresRepository) DeleteEnvironment(ctx context.Context, tenantID, id string) error {
	return storage.WithTransaction(ctx, r.pool, func(ctx context.Context, _ pgx.Tx) error {
		before, err := r.GetEnvironment(ctx, tenantID, id)
		if err != nil {
			return err
		}
		if _, err := r.pool.Exec(ctx, `DELETE FROM environments WHERE tenant_id=$1 AND id=$2`, tenantID, id); err != nil {
			if isForeignKeyViolation(err) {
				return ErrEnvironmentInUse
			}
			return fmt.Errorf("delete environment: %w", err)
		}
		return events.Publish(ctx, r.pool, environmentEvent(events.EnvironmentDeleted, *before, nil))
	})
}

// ListAgentTypesByBundle returns the live agents in a tenant assigned the skill bundle slug.
func (r *PostgresRepository) ListAgentTypesByBundle(ctx context.Context, tenantID, slug string) ([]AgentType, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+agentTypeColumns+`
		FROM agent_types
		WHERE tenant_id = $1 AND deleted_at IS NULL
		  AND id IN (SELECT agent_type_id FROM agent_bundles WHERE bundle_slug = $2)
		ORDER BY created_at DESC`, tenantID, slug)
	if err != nil {
		return nil, fmt.Errorf("query agent_types by bundle: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (AgentType, error) {
		at, err := scanAgentType(row)
		if err != nil {
			return AgentType{}, err
		}
		return *at, nil
	})
}

// ListAgentTypesByEnvironment returns the agents in a tenant an environment is attached to.
func (r *PostgresRepository) ListAgentTypesByEnvironment(ctx context.Context, tenantID, environmentID string) ([]AgentType, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+agentTypeColumns+`
		FROM agent_types
		WHERE tenant_id = $1 AND deleted_at IS NULL
		  AND id IN (SELECT agent_type_id FROM agent_environments WHERE environment_id = $2)
		ORDER BY created_at DESC`, tenantID, environmentID)
	if err != nil {
		return nil, fmt.Errorf("query agent_types by environment: %w", err)
	}
	defer rows.Close()

	var out []AgentType
	for rows.Next() {
		at, err := scanAgentType(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *at)
	}
	return out, rows.Err()
}

// marshalConnectors serializes a connector slice to JSONB text, normalizing nil
// to [] so the column never stores a JSON null.
func marshalConnectors(connectors []Connector) (string, error) {
	if connectors == nil {
		connectors = []Connector{}
	}
	b, err := json.Marshal(connectors)
	if err != nil {
		return "", fmt.Errorf("marshal connectors: %w", err)
	}
	return string(b), nil
}

func scanEnvironment(s scanner) (*Environment, error) {
	var e Environment
	var connectorsJSON []byte
	err := s.Scan(&e.ID, &e.TenantID, &e.Slug, &e.Name, &e.Description, &e.SandboxImage,
		&e.Size.CPU, &e.Size.Memory, &e.Size.Disk, &e.EgressHosts, &connectorsJSON, &e.Source, &e.ResourceUID, &e.ResourceGeneration, &e.Repository, &e.CreatedAt, &e.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scan environment: %w", err)
	}
	if len(connectorsJSON) > 0 {
		if uErr := json.Unmarshal(connectorsJSON, &e.Connectors); uErr != nil {
			return nil, fmt.Errorf("unmarshal environment connectors: %w", uErr)
		}
	}
	// A row the previous release wrote has no display name.
	if e.Name == "" {
		e.Name = e.Slug
	}
	if e.Connectors == nil {
		e.Connectors = []Connector{}
	}
	if e.EgressHosts == nil {
		e.EgressHosts = []string{}
	}
	return &e, nil
}
