package skills

import (
	"context"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// describe returns the catalog entry of each ref its Marketplace serves. A ref
// whose Marketplace is gone or no longer serves it is absent. A ref whose
// Marketplace cannot be read carries no skill, and the Marketplace is returned
// as failed.
func (s *Service) describe(ctx context.Context, tenantID string, refs []SkillRef) (map[SkillRef]BundleSkill, []failedMarketplace, error) {
	ms, byMarketplace := s.bundleMarketplaces(tenantID, refs)
	indexes, errs := s.readIndexes(ctx, ms)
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
		for _, ref := range byMarketplace[m.Slug] {
			if summary, ok := indexes[i].cat.find(ref.Path); ok {
				skill := base
				skill.Path, skill.Skill, skill.Commit = ref.Path, &summary, indexes[i].head.SHA
				out[ref] = skill
			}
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

func (s *Service) logBundleFailure(ctx context.Context, msg string, m *Marketplace, path string, err error) {
	s.logger.Warn(ctx, msg,
		logging.Field{Key: "tenant", Value: m.TenantID},
		logging.Field{Key: "marketplace", Value: m.Slug},
		logging.Field{Key: "path", Value: path},
		logging.Field{Key: "error", Value: err.Error()},
	)
}
