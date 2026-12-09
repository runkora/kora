package agents

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// Agent skill bundle assignment (docs/adr/2026-11-26-skill-bundles.md, Decision 3).

var (
	// ErrUnknownBundle refuses an API write that names a skill bundle the tenant does not have (400).
	ErrUnknownBundle = errors.New("the tenant has no skill bundle")
	// ErrBundlesUnavailable means skills-service could not list the tenant's bundles (503).
	ErrBundlesUnavailable = errors.New("skill bundles are unavailable")
)

// bundleSlugSource lists the slugs of a tenant's skill bundles. The skills-service client implements it.
type bundleSlugSource interface {
	BundleSlugs(ctx context.Context, tenantID string) ([]string, error)
}

// SetBundleSource checks API bundle assignments against src and leaves out
// deleted bundles on reads.
func (s *AgentTypeService) SetBundleSource(src bundleSlugSource) { s.bundles = src }

// checkBundles returns slugs sorted and deduplicated. An API write fails with
// ErrUnknownBundle on a slug the tenant does not have, unless the agent already
// holds it in kept. A declared write is not checked: its bundles may be applied after it.
func (s *AgentTypeService) checkBundles(ctx context.Context, tenantID string, slugs, kept []string) ([]string, error) {
	out := slices.Compact(slices.Sorted(slices.Values(slugs)))
	if out == nil {
		out = []string{}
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
