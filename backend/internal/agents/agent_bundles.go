package agents

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/runkora/kora/backend/internal/platform/declarative/v1alpha1"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/observability"
)

// Agent skill bundle assignment (docs/adr/2026-11-26-skill-bundles.md, Decision 3).

var (
	// ErrUnknownBundle refuses an API write that names a skill bundle the tenant does not have (400).
	ErrUnknownBundle = errors.New("the tenant has no skill bundle")
	// ErrBundlesUnavailable means skills-service could not list the tenant's bundles (503).
	ErrBundlesUnavailable = errors.New("skill bundles are unavailable")
	// ErrTooManyBundles refuses a write that assigns more bundles than an agent holds (400).
	ErrTooManyBundles = errors.New("too many skill bundles")
	// errBundleFilterUnwired is a kora-agents setup fault: SetBundleAgents was never called (500).
	errBundleFilterUnwired = errors.New("the agent list's bundle filter has no store")
)

// maxAgentBundles is the bundles one agent holds, the Agent resource's limit too.
const maxAgentBundles = v1alpha1.MaxAgentBundles

// bundleSlugSource lists the slugs of a tenant's skill bundles. The skills-service client implements it.
type bundleSlugSource interface {
	BundleSlugs(ctx context.Context, tenantID string) ([]string, error)
}

// SetBundleSource checks API bundle assignments against src and leaves out
// deleted bundles on reads.
func (s *AgentTypeService) SetBundleSource(src bundleSlugSource) { s.bundles = src }

// agentsByBundle lists the live agent types in a tenant assigned a bundle slug.
// The Postgres repository implements it.
type agentsByBundle interface {
	ListAgentTypesByBundle(ctx context.Context, tenantID, slug string) ([]AgentType, error)
}

// SetBundleAgents serves the agent list's bundle filter from store.
func (s *AgentTypeService) SetBundleAgents(store agentsByBundle) { s.bundleAgents = store }

// ListAgentTypesByBundle returns the agent types the principal in ctx may read
// that are assigned the skill bundle slug. A deleted bundle has no agents.
func (s *AgentTypeService) ListAgentTypesByBundle(ctx context.Context, slug string) ([]AgentType, error) {
	tenantID := tenantFromContext(ctx)
	ctx, span := agentsTracer.Start(ctx, "agents.ListAgentTypesByBundle")
	defer span.End()
	if s.bundleAgents == nil {
		observability.RecordFailure(span, errBundleFilterUnwired, errBundleFilterUnwired)
		return nil, errBundleFilterUnwired
	}
	types, err := s.bundleAgents.ListAgentTypesByBundle(ctx, tenantID, slug)
	if err != nil {
		observability.RecordFailure(span, err, errSpanListAgentTypes)
		return nil, err
	}
	if types, err = s.authz.filterAgentTypes(ctx, types); err != nil {
		return nil, err
	}
	s.setCallerAccess(ctx, types)
	s.liveBundles(ctx, tenantID, types)
	return slices.DeleteFunc(types, func(at AgentType) bool { return !slices.Contains(at.Bundles, slug) }), nil
}

// checkBundles returns slugs sorted and deduplicated. An API write fails with
// ErrUnknownBundle on a slug the tenant does not have, unless the agent already
// holds it in kept. A declared write is not checked: its bundles may be applied after it.
func (s *AgentTypeService) checkBundles(ctx context.Context, tenantID string, slugs, kept []string) ([]string, error) {
	out := slices.Compact(slices.Sorted(slices.Values(slugs)))
	if out == nil {
		out = []string{}
	}
	if len(out) > maxAgentBundles {
		return nil, fmt.Errorf("%w: %d bundles, at most %d", ErrTooManyBundles, len(out), maxAgentBundles)
	}
	added := slices.DeleteFunc(slices.Clone(out), func(slug string) bool { return slices.Contains(kept, slug) })
	if _, declared := declaredFromContext(ctx); declared || s.bundles == nil || len(added) == 0 {
		return out, nil
	}
	known, err := s.bundles.BundleSlugs(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrBundlesUnavailable, err)
	}
	for _, slug := range added {
		if !slices.Contains(known, slug) {
			return nil, fmt.Errorf("%w: %q", ErrUnknownBundle, slug)
		}
	}
	return out, nil
}

// applyBundleUpdate replaces at's bundles with slugs. Nil leaves them unchanged.
func (s *AgentTypeService) applyBundleUpdate(ctx context.Context, at *AgentType, slugs *[]string) error {
	if slugs == nil {
		return nil
	}
	bundles, err := s.checkBundles(ctx, at.TenantID, *slugs, at.Bundles)
	if err != nil {
		return err
	}
	at.Bundles = bundles
	return nil
}

// readLookupTimeout bounds the bundle lookup of a read, which falls back to the stored slugs.
const readLookupTimeout = 2 * time.Second

// liveBundles leaves out of each agent the slugs that name no bundle of the
// tenant. A failed or slow lookup leaves the stored slugs, so a read never fails on it.
func (s *AgentTypeService) liveBundles(ctx context.Context, tenantID string, ats []AgentType) {
	if s.bundles == nil || !slices.ContainsFunc(ats, func(at AgentType) bool { return len(at.Bundles) > 0 }) {
		return
	}
	lookupCtx, cancel := context.WithTimeout(ctx, readLookupTimeout)
	defer cancel()
	known, err := s.bundles.BundleSlugs(lookupCtx, tenantID)
	if err != nil {
		s.logger.Warn(ctx, "skill bundle lookup failed, agent bundles shown as stored", logging.Field{Key: "error", Value: err.Error()})
		return
	}
	for i := range ats {
		ats[i].Bundles = slices.DeleteFunc(slices.Clone(ats[i].Bundles), func(slug string) bool { return !slices.Contains(known, slug) })
	}
}
