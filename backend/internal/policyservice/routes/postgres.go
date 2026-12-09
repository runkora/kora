package routes

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/runkora/kora/backend/internal/platform/storage"
)

// PostgresRepository persists route registrations in policy_route_registrations.
type PostgresRepository struct {
	pool *storage.Pool
}

// NewPostgresRepository creates a PostgresRepository.
func NewPostgresRepository(pool *storage.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

// Upsert replaces the routes and scopes of the registration's (service, tenant)
// row and marks it seen now. It reports whether the routes or scopes differ
// from the stored row, which a periodic re-registration of the same catalog does not.
func (r *PostgresRepository) Upsert(ctx context.Context, reg *Registration) (bool, error) {
	routeScopes, scopes := reg.Routes, reg.Scopes
	if routeScopes == nil {
		routeScopes = []RouteScope{}
	}
	if scopes == nil {
		scopes = []ScopeDeclaration{}
	}
	routesJSON, err := json.Marshal(routeScopes)
	if err != nil {
		return false, fmt.Errorf("encode routes: %w", err)
	}
	scopesJSON, err := json.Marshal(scopes)
	if err != nil {
		return false, fmt.Errorf("encode scopes: %w", err)
	}

	// prev reads the row as it was before the statement's insert or update.
	var changed bool
	err = r.pool.QueryRow(ctx, `
		WITH prev AS (
			SELECT routes, scopes FROM policy_route_registrations
			WHERE service = $1 AND tenant_id = $2
		), upsert AS (
			INSERT INTO policy_route_registrations (service, tenant_id, routes, scopes, last_seen_at)
			VALUES ($1, $2, $3::jsonb, $4::jsonb, now())
			ON CONFLICT (service, tenant_id) DO UPDATE
			SET routes = EXCLUDED.routes,
			    scopes = EXCLUDED.scopes,
			    last_seen_at = EXCLUDED.last_seen_at
		)
		SELECT NOT EXISTS (SELECT 1 FROM prev WHERE routes = $3::jsonb AND scopes = $4::jsonb)`,
		reg.Service, reg.TenantID, string(routesJSON), string(scopesJSON),
	).Scan(&changed)
	if err != nil {
		return false, fmt.Errorf("upsert route registration %s/%s: %w", reg.Service, reg.TenantID, err)
	}
	return changed, nil
}

// List returns every registration in service and tenant order.
func (r *PostgresRepository) List(ctx context.Context) ([]*Registration, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT service, tenant_id, routes, scopes, last_seen_at
		FROM policy_route_registrations
		ORDER BY service, tenant_id`)
	if err != nil {
		return nil, fmt.Errorf("list route registrations: %w", err)
	}
	defer rows.Close()

	var out []*Registration
	for rows.Next() {
		reg := &Registration{}
		if err := rows.Scan(&reg.Service, &reg.TenantID, &reg.Routes, &reg.Scopes, &reg.RegisteredAt); err != nil {
			return nil, fmt.Errorf("scan route registration: %w", err)
		}
		out = append(out, reg)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("route registration rows: %w", err)
	}
	return out, nil
}

// DeleteStale deletes the registrations last seen more than ttl before the
// newest registration and returns how many it deleted. Measuring from the
// newest renewal keeps every row through an outage that stops all renewals.
func (r *PostgresRepository) DeleteStale(ctx context.Context, ttl time.Duration) (int64, error) {
	tag, err := r.pool.Exec(ctx, `
		DELETE FROM policy_route_registrations
		WHERE last_seen_at < (SELECT max(last_seen_at) FROM policy_route_registrations) - make_interval(secs => $1)`,
		ttl.Seconds())
	if err != nil {
		return 0, fmt.Errorf("delete stale route registrations: %w", err)
	}
	return tag.RowsAffected(), nil
}
