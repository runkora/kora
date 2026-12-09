package skills

import (
	"context"
	"slices"
	"time"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// bundledSkills lists the skill paths a tenant's bundles reference in one
// Marketplace. The bundle repository implements it.
type bundledSkills interface {
	BundledPaths(ctx context.Context, tenantID, marketplace string) ([]string, error)
}

// describe returns the catalog entry of each ref its Marketplace serves. A ref
// whose Marketplace is gone or no longer serves it is absent. A ref whose
// Marketplace cannot be read carries no skill, and the Marketplace is returned
// as failed.
func (s *Service) describe(ctx context.Context, tenantID string, refs []SkillRef) (map[SkillRef]BundleSkill, []failedMarketplace, error) {
	ms, byMarketplace := s.bundleMarketplaces(tenantID, refs)
	indexes, errs := s.readIndexes(ctx, ms, false)
	out := make(map[SkillRef]BundleSkill, len(refs))
	var failed []failedMarketplace
	for i, m := range ms {
		base := BundleSkill{Marketplace: m.Slug, Repository: m.Repository(), Ref: m.Ref}
		if err := errs[i]; err != nil {
			if !isMarketplaceFailure(err) {
				return nil, nil, err
			}
			failed = append(failed, failedMarketplace{slug: m.Slug, err: err})
			for _, ref := range byMarketplace[m.Slug] {
				skill := base
				skill.Path = ref.Path
				out[ref] = skill
			}
			continue
		}
		for _, indexed := range indexes[i].index {
			ref := SkillRef{Marketplace: m.Slug, Path: indexed.Path}
			if !slices.Contains(byMarketplace[m.Slug], ref) {
				continue
			}
			skill := base
			skill.Path, skill.Skill, skill.Commit = indexed.Path, &indexed.SkillSummary, indexes[i].head.SHA
			out[ref] = skill
		}
	}
	return out, failed, nil
}

// bundleMarketplaces returns the tenant's Marketplaces that refs name, in
// first-use order, with the refs of each. A Marketplace the tenant no longer
// has is left out.
func (s *Service) bundleMarketplaces(tenantID string, refs []SkillRef) ([]*Marketplace, map[string][]SkillRef) {
	var ms []*Marketplace
	byMarketplace := map[string][]SkillRef{}
	for _, ref := range refs {
		if _, seen := byMarketplace[ref.Marketplace]; !seen {
			if m, ok := s.registry.Find(tenantID, ref.Marketplace); ok {
				ms = append(ms, m)
			}
		}
		byMarketplace[ref.Marketplace] = append(byMarketplace[ref.Marketplace], ref)
	}
	return ms, byMarketplace
}

// fillBundled caches each ref at its Marketplace's served commit, outside the
// cache budget. A failure is logged; the next read fills the skill again.
func (s *Service) fillBundled(ctx context.Context, tenantID string, refs []SkillRef) {
	ms, byMarketplace := s.bundleMarketplaces(tenantID, refs)
	for _, m := range ms {
		sv, err := s.head(ctx, m)
		if err == nil {
			sv, err = s.withIndex(ctx, m, sv, false)
		}
		if err != nil {
			s.logBundleFailure(ctx, "failed to read a marketplace for a bundle fill", m, "", err)
			continue
		}
		paths := make([]string, 0, len(byMarketplace[m.Slug]))
		for _, ref := range byMarketplace[m.Slug] {
			paths = append(paths, ref.Path)
		}
		s.fillPaths(ctx, m, sv, paths)
	}
}

// staleCommitTTL is how long the bundled skills of a commit a Marketplace no
// longer serves are kept, for run starts that resolved the commit just before.
const staleCommitTTL = 15 * time.Minute

// fillCommit caches every skill the tenant's bundles reference in m at the
// commit a crawl just stored, and expires those skills at previous soon.
func (s *Service) fillCommit(ctx context.Context, m *Marketplace, sv served, previous string) {
	paths, err := s.bundles.BundledPaths(ctx, m.TenantID, m.Slug)
	if err != nil {
		s.logBundleFailure(ctx, "failed to list bundled skills", m, "", err)
		return
	}
	if previous != "" && len(paths) > 0 {
		if err := s.cache.ExpireSkills(ctx, m, previous, paths, staleCommitTTL); err != nil {
			s.logBundleFailure(ctx, "failed to expire the previous commit's bundled skills", m, "", err)
		}
	}
	s.fillPaths(ctx, m, sv, paths)
}

// fillPaths fills each path of sv's index that is not cached at its commit. A
// skill past the commit's bundle budget is left to be read on each use.
func (s *Service) fillPaths(ctx context.Context, m *Marketplace, sv served, paths []string) {
	for _, skill := range sv.index {
		if !slices.Contains(paths, skill.Path) {
			continue
		}
		cached, ok, err := s.cache.GetSkill(ctx, m, sv.head.SHA, skill.Path)
		if err == nil && ok && cached.Limits == sv.head.Limits {
			continue
		}
		fits, err := s.cache.Fits(ctx, m, sv.head.SHA, skill.bytes(), true)
		if err != nil || !fits {
			if err != nil {
				s.logBundleFailure(ctx, "failed to read the bundle budget", m, skill.Path, err)
			}
			continue
		}
		if _, err := s.fillShared(ctx, m, sv.head, skill, true); err != nil {
			s.logBundleFailure(ctx, "failed to fill bundled skill", m, skill.Path, err)
		}
	}
}

// isBundled reports whether a bundle of m's tenant references path. A failed
// lookup counts the skill as browsed, so the budget still applies.
func (s *Service) isBundled(ctx context.Context, m *Marketplace, path string) bool {
	if s.bundles == nil {
		return false
	}
	paths, err := s.bundles.BundledPaths(ctx, m.TenantID, m.Slug)
	if err != nil {
		s.logBundleFailure(ctx, "failed to list bundled skills", m, path, err)
		return false
	}
	return slices.Contains(paths, path)
}

func (s *Service) logBundleFailure(ctx context.Context, msg string, m *Marketplace, path string, err error) {
	s.logger.Warn(ctx, msg,
		logging.Field{Key: "tenant", Value: m.TenantID},
		logging.Field{Key: "marketplace", Value: m.Slug},
		logging.Field{Key: "path", Value: path},
		logging.Field{Key: "error", Value: err.Error()},
	)
}
