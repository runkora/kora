package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel/trace"

	"github.com/runkora/kora/backend/internal/platform/observability"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

// lockTenantLinks serializes linking in a tenant until the transaction ends.
// A join takes it before any run row lock. A start takes it after inserting its
// own row, which no other transaction can see yet.
func (r *PostgresRepository) lockTenantLinks(ctx context.Context, tenantID string) error {
	if _, err := r.pool.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('kora_run_link:' || $1, 0))`, tenantID); err != nil {
		return fmt.Errorf("lock tenant links: %w", err)
	}
	return nil
}

// lockInSavepoint takes the tenant lock in a savepoint. A failure leaves the transaction usable.
func (r *PostgresRepository) lockInSavepoint(ctx context.Context, tenantID string) error {
	return storage.WithSavepoint(ctx, func(ctx context.Context) error { return r.lockTenantLinks(ctx, tenantID) })
}

// recordOwnSources adds the run's own sources to it and records their objects,
// in the caller's transaction. It returns the run's link chain, "" for none,
// and the sources whose objects are new to the run.
func (r *PostgresRepository) recordOwnSources(ctx context.Context, tenantID, runID string, own []RunSource) (string, []RunSource, error) {
	chain, err := r.appendOwnSources(ctx, tenantID, runID, own)
	if err != nil {
		return "", nil, err
	}
	keys, err := r.insertRunObjects(ctx, tenantID, runID, own)
	if err != nil {
		return "", nil, err
	}
	var added []RunSource
	for _, s := range own {
		if s.Object != nil && slices.Contains(keys, s.Object.Key) {
			added = append(added, s)
		}
	}
	return chain, added, nil
}

// linkInSavepoint links the run in a savepoint. A failure rolls back the link
// alone, and the caller still commits the start or join with the run's own
// sources. The caller holds the tenant lock.
func (r *PostgresRepository) linkInSavepoint(ctx context.Context, tenantID, runID string, own []RunSource, chain, linkRunID string) (runLink, error) {
	ctx, span := agentsTracer.Start(ctx, "agents.LinkRun", trace.WithAttributes(observability.RunIDKey.String(runID)))
	defer span.End()
	var link runLink
	err := storage.WithSavepoint(ctx, func(ctx context.Context) error {
		var err error
		link, err = r.linkRun(ctx, tenantID, runID, own, chain, linkRunID)
		return err
	})
	if err != nil {
		observability.RecordFailure(span, err, errSpanLinkRun)
		return runLink{}, err
	}
	if link.chainID != "" {
		span.SetAttributes(observability.LinkChainIDKey.String(link.chainID))
	}
	if origin, ok := linkOrigin(own); ok {
		span.SetAttributes(observability.SourceOriginKey.String(string(origin)))
	}
	span.SetAttributes(sourceSpanAttributes(own)...)
	return link, nil
}

// linkRun joins the run, whose chain is chain, with every run of the tenant
// that holds one of its linkable objects and with linkRunID, and propagates
// sources across the chain.
func (r *PostgresRepository) linkRun(ctx context.Context, tenantID, runID string, own []RunSource, chain, linkRunID string) (runLink, error) {
	var link runLink
	peers, peerChains, err := r.linkPeers(ctx, tenantID, runID, own, linkRunID)
	if err != nil {
		return link, err
	}
	chains := slices.Clone(peerChains)
	if chain != "" {
		chains = append(chains, chain)
	}
	slices.Sort(chains)
	chains = slices.Compact(chains)
	if len(peers) == 0 && chain == "" {
		return link, nil
	}
	if link.chainID, link.merged, err = r.mergeChains(ctx, tenantID, chains); err != nil {
		return link, err
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE runs SET link_chain_id = $3::uuid
		WHERE tenant_id = $1 AND (id = ANY($2) OR link_chain_id = ANY($4::uuid[]))
		  AND link_chain_id IS DISTINCT FROM $3::uuid`,
		tenantID, append(peers, runID), link.chainID, link.merged)
	if err != nil {
		return link, fmt.Errorf("join link chain: %w", err)
	}
	link.joined = tag.RowsAffected() > 0
	// A run that stays in its chain only adds its new sources to the others.
	from := ""
	if !link.joined && len(link.merged) == 0 {
		if len(own) == 0 {
			return link, nil
		}
		from = runID
	}
	return link, r.propagateSources(ctx, tenantID, link.chainID, from, own)
}

// appendOwnSources merges sources into the run's stored list and returns the run's link chain, "" for none.
func (r *PostgresRepository) appendOwnSources(ctx context.Context, tenantID, runID string, own []RunSource) (string, error) {
	var stored []byte
	var chain *string
	err := r.pool.QueryRow(ctx, `SELECT sources, link_chain_id::text FROM runs WHERE id = $1 AND tenant_id = $2 FOR UPDATE`,
		runID, tenantID).Scan(&stored, &chain)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("read run sources: %w", err)
	}
	var existing []RunSource
	if err := json.Unmarshal(stored, &existing); err != nil {
		return "", fmt.Errorf("decode run sources: %w", err)
	}
	return storage.Deref(chain), r.writeSources(ctx, tenantID, runID, existing, own)
}

// writeSources merges add into the run's existing sources and writes them when they changed.
func (r *PostgresRepository) writeSources(ctx context.Context, tenantID, runID string, existing, add []RunSource) error {
	merged := mergeRunSources(existing, add)
	if len(merged) == len(existing) && (len(merged) == 0 || reflect.DeepEqual(merged, existing)) {
		return nil
	}
	b, err := json.Marshal(merged)
	if err != nil {
		return fmt.Errorf("encode run sources: %w", err)
	}
	if _, err := r.pool.Exec(ctx, `UPDATE runs SET sources = $2, updated_at = $3 WHERE id = $1 AND tenant_id = $4`, runID, b, time.Now().UTC(), tenantID); err != nil {
		return fmt.Errorf("write run sources: %w", err)
	}
	return nil
}

// insertRunObjects records the objects of the run's own sources and returns the keys the run did not hold yet.
func (r *PostgresRepository) insertRunObjects(ctx context.Context, tenantID, runID string, own []RunSource) ([]string, error) {
	var keys, providers, kinds, refs, origins []string
	var linkable []bool
	for _, s := range own {
		if s.Object == nil {
			continue
		}
		origin := s.Origin
		if origin == "" {
			origin = RunSourceDirect
		}
		keys = append(keys, s.Object.Key)
		providers = append(providers, s.Object.Provider())
		kinds = append(kinds, string(s.Object.Kind))
		refs = append(refs, s.Object.Ref)
		linkable = append(linkable, s.Object.Linkable)
		origins = append(origins, string(origin))
	}
	if len(keys) == 0 {
		return nil, nil
	}
	rows, err := r.pool.Query(ctx, `
		INSERT INTO run_objects (tenant_id, object_key, run_id, provider, kind, ref, linkable, origin)
		SELECT $1, k, $2, p, kd, NULLIF(rf, ''), l, o
		FROM unnest($3::text[], $4::text[], $5::text[], $6::text[], $7::bool[], $8::text[]) AS u(k, p, kd, rf, l, o)
		ON CONFLICT DO NOTHING
		RETURNING object_key`, tenantID, runID, keys, providers, kinds, refs, linkable, origins)
	if err != nil {
		return nil, fmt.Errorf("insert run objects: %w", err)
	}
	added, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("insert run objects: %w", err)
	}
	return added, nil
}

// linkPeers returns the other runs of the tenant that hold one of the run's
// linkable objects, linkRunID when it is a run of the tenant, and the link chains they belong to.
func (r *PostgresRepository) linkPeers(ctx context.Context, tenantID, runID string, own []RunSource, linkRunID string) (peers, chains []string, err error) {
	var keys []string
	for _, s := range own {
		if s.Object != nil && s.Object.Linkable {
			keys = append(keys, s.Object.Key)
		}
	}
	if len(keys) == 0 && linkRunID == "" {
		return nil, nil, nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT o.run_id, COALESCE(r.link_chain_id::text, '')
		FROM run_objects o JOIN runs r ON r.id = o.run_id AND r.tenant_id = o.tenant_id
		WHERE o.tenant_id = $1 AND o.object_key = ANY($2) AND o.linkable AND o.run_id <> $3
		UNION
		SELECT id, COALESCE(link_chain_id::text, '') FROM runs WHERE tenant_id = $1 AND id = $4 AND id <> $3`,
		tenantID, keys, runID, linkRunID)
	if err != nil {
		return nil, nil, fmt.Errorf("find linked runs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, chain string
		if err := rows.Scan(&id, &chain); err != nil {
			return nil, nil, fmt.Errorf("scan linked run: %w", err)
		}
		peers = append(peers, id)
		if chain != "" {
			chains = append(chains, chain)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("find linked runs: %w", err)
	}
	return peers, chains, nil
}

// mergeChains returns the oldest of chains and the others, which it marks as
// merged into it. With no chain it creates one.
func (r *PostgresRepository) mergeChains(ctx context.Context, tenantID string, chains []string) (string, []string, error) {
	if len(chains) == 0 {
		id := uuid.NewString()
		if _, err := r.pool.Exec(ctx, `INSERT INTO run_link_chains (id, tenant_id, created_at) VALUES ($1, $2, $3)`,
			id, tenantID, time.Now().UTC()); err != nil {
			return "", nil, fmt.Errorf("create link chain: %w", err)
		}
		return id, nil, nil
	}
	var winner string
	if err := r.pool.QueryRow(ctx, `
		SELECT id::text FROM run_link_chains WHERE tenant_id = $1 AND id = ANY($2::uuid[])
		ORDER BY created_at, id LIMIT 1`, tenantID, chains).Scan(&winner); err != nil {
		return "", nil, fmt.Errorf("read link chains: %w", err)
	}
	losers := slices.DeleteFunc(slices.Clone(chains), func(c string) bool { return c == winner })
	if len(losers) == 0 {
		return winner, nil, nil
	}
	if _, err := r.pool.Exec(ctx, `UPDATE run_link_chains SET merged_into = $3 WHERE tenant_id = $1 AND id = ANY($2::uuid[])`,
		tenantID, losers, winner); err != nil {
		return "", nil, fmt.Errorf("merge link chains: %w", err)
	}
	return winner, losers, nil
}

// propagateSources gives every run of the chain the own sources of every other
// run in it. With from set, the other runs gain only added, as from's sources.
func (r *PostgresRepository) propagateSources(ctx context.Context, tenantID, chainID, from string, added []RunSource) error {
	rows, err := r.pool.Query(ctx, `
		SELECT id, sources FROM runs WHERE tenant_id = $1 AND link_chain_id = $2
		ORDER BY created_at, id FOR UPDATE`, tenantID, chainID)
	if err != nil {
		return fmt.Errorf("read link chain: %w", err)
	}
	var members []linkMember
	for rows.Next() {
		var m linkMember
		var raw []byte
		if err := rows.Scan(&m.id, &raw); err != nil {
			rows.Close()
			return fmt.Errorf("scan link chain run: %w", err)
		}
		if err := json.Unmarshal(raw, &m.sources); err != nil {
			rows.Close()
			return fmt.Errorf("decode run sources: %w", err)
		}
		members = append(members, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read link chain: %w", err)
	}
	source := members
	if from != "" {
		source = []linkMember{{id: from, sources: added}}
	}
	for _, m := range members {
		if err := r.writeSources(ctx, tenantID, m.id, m.sources, inheritedSources(m.id, source)); err != nil {
			return err
		}
	}
	return nil
}

// inferredSources are the sources of objects the tenant already holds that
// refs cite, at most maxInferredObjects (PD2: a reference never starts a
// chain). Each copies the link of a run that holds the object and takes the
// origin inferred. An object that no run's source list still shows is left
// out. The caller holds the tenant lock.
func (r *PostgresRepository) inferredSources(ctx context.Context, tenantID, runID string, refs []RunReference) ([]RunSource, error) {
	providers, values := make([]string, len(refs)), make([]string, len(refs))
	for i, ref := range refs {
		providers[i], values[i] = string(ref.Provider), ref.Ref
	}
	// Objects the run holds already take no slot, and the slots go in the order the references came.
	rows, err := r.pool.Query(ctx, `
		SELECT kind, linkable, src FROM (
		    SELECT DISTINCT ON (o.object_key) o.kind, o.linkable, s.src, q.n
		    FROM run_objects o
		    JOIN unnest($2::text[], $3::text[]) WITH ORDINALITY AS q(provider, ref, n) ON q.provider = o.provider AND q.ref = o.ref
		    CROSS JOIN LATERAL (
		        SELECT e AS src FROM runs h, jsonb_array_elements(h.sources) e
		        WHERE h.id = o.run_id AND h.tenant_id = o.tenant_id AND e->'object'->>'key' = o.object_key
		        LIMIT 1) s
		    WHERE o.tenant_id = $1 AND o.linkable AND NOT EXISTS (
		        SELECT 1 FROM run_objects m WHERE m.tenant_id = $1 AND m.run_id = $4 AND m.object_key = o.object_key)
		    ORDER BY o.object_key, q.n, o.created_at) held
		ORDER BY n
		LIMIT $5`, tenantID, providers, values, runID, maxInferredObjects)
	if err != nil {
		return nil, fmt.Errorf("find referenced objects: %w", err)
	}
	defer rows.Close()
	var out []RunSource
	for rows.Next() {
		var kind string
		var linkable bool
		var s RunSource
		if err := rows.Scan(&kind, &linkable, &s); err != nil {
			return nil, fmt.Errorf("scan referenced object: %w", err)
		}
		if s.Object == nil {
			continue
		}
		s.Kind, s.Origin, s.FromRun = RunSourceKind(kind), RunSourceInferred, ""
		s.Object.Kind, s.Object.Linkable = RunSourceKind(kind), linkable
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("find referenced objects: %w", err)
	}
	return out, nil
}
