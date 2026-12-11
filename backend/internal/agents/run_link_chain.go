package agents

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel/trace"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/observability"
)

// The run chain view (docs/adr/2026-12-11-run-chain-view.md).

// maxLinkChainRuns caps the runs one link chain read returns.
const maxLinkChainRuns = 100

// LinkChain is a run's link chain as the run page shows it.
type LinkChain struct {
	// Runs are the chain's runs the caller may read, oldest first, with their usage. The open run is always one of them.
	Runs []Run `json:"runs"`
	// LinkedBy is the label of the object the chain started from, nil when unknown.
	LinkedBy *string `json:"linked_by"`
}

// linkChainReader is the storage the link chain read uses.
type linkChainReader interface {
	// linkChainRuns returns up to limit of the chain's runs in scope, oldest first, and the chain's label.
	linkChainRuns(ctx context.Context, tenantID, chainID string, scope RunScope, limit int) ([]Run, string, error)
}

// SetLinkChainReader installs the storage the link chain read uses. When unset, the read is ErrNotFound.
func (s *RunService) SetLinkChainReader(r linkChainReader) { s.chains = r }

// LinkChain returns the runs of the run's link chain that the caller may read, under the run list's scope,
// each with its usage. A run in no chain returns just that run.
func (s *RunService) LinkChain(ctx context.Context, runID string) (LinkChain, error) {
	ctx, span := agentsTracer.Start(ctx, "agents.LinkChain", trace.WithAttributes(observability.RunIDKey.String(runID)))
	defer span.End()
	if s.chains == nil {
		return LinkChain{}, ErrNotFound
	}
	run, _, err := s.loadRunForAction(ctx, runID, "read")
	if err != nil {
		return LinkChain{}, err
	}
	out := LinkChain{Runs: []Run{*run}}
	if run.LinkChainID != "" {
		span.SetAttributes(observability.LinkChainIDKey.String(run.LinkChainID))
		scope, scopeErr := s.readableRunScope(ctx, run.TenantID)
		if scopeErr != nil {
			observability.RecordFailure(span, scopeErr, errSpanRunScope)
			return LinkChain{}, scopeErr
		}
		if out, err = s.readLinkChain(ctx, run, scope); err != nil {
			observability.RecordFailure(span, err, errSpanReadLinkChain)
			return LinkChain{}, err
		}
	}
	// One query covers the usage of every run, as on the run list.
	ids := make([]string, len(out.Runs))
	for i, r := range out.Runs {
		ids[i] = r.ID
	}
	usage, err := s.repo.RunUsageTotals(ctx, run.TenantID, ids)
	if err != nil {
		observability.RecordFailure(span, err, errSpanLinkChainUsage)
		return LinkChain{}, fmt.Errorf("link chain usage: %w", err)
	}
	for i := range out.Runs {
		out.Runs[i].Usage = usage[out.Runs[i].ID]
	}
	return out, nil
}

// readLinkChain reads the chain of run under the caller's run list scope.
func (s *RunService) readLinkChain(ctx context.Context, run *Run, scope RunScope) (LinkChain, error) {
	runs, label, err := s.chains.linkChainRuns(ctx, run.TenantID, run.LinkChainID, scope, maxLinkChainRuns)
	if err != nil {
		return LinkChain{}, err
	}
	// The open run stays in the chain past the cap, in start order.
	if !slices.ContainsFunc(runs, func(r Run) bool { return r.ID == run.ID }) {
		runs = append(runs, *run)
		slices.SortStableFunc(runs, func(a, b Run) int {
			return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
		})
	}
	out := LinkChain{Runs: runs}
	if label != "" {
		out.LinkedBy = &label
	}
	return out, nil
}

// linkChainRuns reads the chain's runs as list rows under scope, and the label of the first
// direct linkable source of the chain's earliest run that is not deleted. The label is read
// across the whole chain: sources are tenant-wide (run linking PRD, PD6).
func (r *PostgresRepository) linkChainRuns(ctx context.Context, tenantID, chainID string, scope RunScope, limit int) ([]Run, string, error) {
	query, args := appendScope(selectRunRow+` WHERE r.tenant_id=$1 AND r.link_chain_id=$2::uuid AND r.deleted_at IS NULL`,
		[]any{tenantID, chainID}, scope)
	args = append(args, limit)
	query += fmt.Sprintf(" ORDER BY r.created_at, r.id LIMIT $%d", len(args))
	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, "", fmt.Errorf("query link chain runs: %w", err)
	}
	runs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Run, error) {
		run, scanErr := scanRunRow(row)
		if scanErr != nil {
			return Run{}, scanErr
		}
		return *run, nil
	})
	if err != nil {
		return nil, "", fmt.Errorf("read link chain runs: %w", err)
	}
	var raw []byte
	err = r.pool.QueryRow(ctx, `SELECT sources FROM runs WHERE tenant_id=$1 AND link_chain_id=$2::uuid AND deleted_at IS NULL ORDER BY created_at, id LIMIT 1`,
		tenantID, chainID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return runs, "", nil
	}
	if err != nil {
		return nil, "", fmt.Errorf("read link chain start: %w", err)
	}
	var sources []RunSource
	if err := json.Unmarshal(raw, &sources); err != nil {
		return nil, "", fmt.Errorf("decode link chain start: %w", err)
	}
	return runs, chainLabel(sources), nil
}

// chainLabel is the label of the first source that is direct and has a linkable object, "" for none.
func chainLabel(sources []RunSource) string {
	for _, s := range sources {
		if originOrDirect(s.Origin) == RunSourceDirect && s.Object != nil && s.Object.Linkable {
			return s.Label
		}
	}
	return ""
}

// handleLinkChain handles GET /api/v1/runs/{id}/link-chain.
func (c *Controller) handleLinkChain(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	chain, err := c.runs.LinkChain(ctx, r.PathValue("id"))
	if errors.Is(err, ErrNotFound) {
		api.ErrorResponse(ctx, w, c.logger, api.NotFoundError(api.ErrCodeResourceNotFound, "run not found", nil), nil)
		return
	}
	if err != nil {
		api.ErrorResponse(ctx, w, c.logger, api.InternalError(api.ErrCodeInternalError, "failed to read the run's link chain", nil), err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, chain)
}
