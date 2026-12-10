package skills

import (
	"context"
	"errors"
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

// fillBundled caches each ref at its Marketplace's served commit, against the
// commit's bundle budget. A failure is logged; the next read fills the skill again.
func (s *Service) fillBundled(ctx context.Context, tenantID string, refs []SkillRef) {
	ms, byMarketplace := s.bundleMarketplaces(tenantID, refs)
	for _, m := range ms {
		sv, err := s.head(ctx, m)
		if err == nil {
			sv, err = s.withCatalog(ctx, m, sv)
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

// staleCommitTTL is how long the bundled files of a commit a Marketplace no
// longer serves are kept, for run starts that resolved the commit just before.
const staleCommitTTL = 15 * time.Minute

// fillCommit caches every file of the skills the tenant's bundles reference in
// m at the commit a crawl just stored, and expires soon the bundled files only
// previous holds.
func (s *Service) fillCommit(ctx context.Context, m *Marketplace, sv served, previous string) {
	paths, err := s.bundles.BundledPaths(ctx, m.TenantID, m.Slug)
	if err != nil {
		s.logBundleFailure(ctx, "failed to list bundled skills", m, "", err)
		return
	}
	current := s.fillPaths(ctx, m, sv, paths)
	if previous == "" || len(paths) == 0 {
		return
	}
	old, err := s.cache.GetManifests(ctx, m, previous, paths)
	if err != nil {
		s.logBundleFailure(ctx, "failed to read the previous commit's bundled skills", m, "", err)
		return
	}
	var stale []string
	for _, man := range old {
		for _, f := range manifestFiles(man) {
			if !current[f.SHA] {
				stale = append(stale, f.SHA)
			}
		}
	}
	if err := s.cache.ExpireBlobs(ctx, m, stale, staleCommitTTL); err != nil {
		s.logBundleFailure(ctx, "failed to expire the previous commit's bundled files", m, "", err)
	}
}

// fillPaths fills the files of each skill of sv at paths that are not cached,
// against the commit's bundle budget, and returns the blobs the skills hold.
func (s *Service) fillPaths(ctx context.Context, m *Marketplace, sv served, paths []string) map[string]bool {
	blobs := map[string]bool{}
	manifests, err := s.cache.GetManifests(ctx, m, sv.head.SHA, paths)
	if err != nil {
		s.logBundleFailure(ctx, "failed to read bundled skills", m, "", err)
		return blobs
	}
	var files []skillFile
	for i, man := range manifests {
		for _, f := range manifestFiles(man) {
			blobs[f.SHA] = true
			files = append(files, skillFile{skill: paths[i], manifestFile: f})
		}
	}
	_, errs, err := s.readFiles(ctx, m, sv.head.SHA, files, true)
	if err != nil {
		s.logBundleFailure(ctx, "failed to fill bundled skills", m, "", err)
		return blobs
	}
	for i, err := range errs {
		if err != nil && !errors.Is(err, ErrFileNotFound) {
			s.logBundleFailure(ctx, "failed to fill a bundled file", m, files[i].skill+"/"+files[i].Path, err)
		}
	}
	return blobs
}

// manifestFiles returns the files of man, none when it is nil.
func manifestFiles(man *skillManifest) []manifestFile {
	if man == nil {
		return nil
	}
	return man.Files
}

func (s *Service) logBundleFailure(ctx context.Context, msg string, m *Marketplace, path string, err error) {
	s.logger.Warn(ctx, msg,
		logging.Field{Key: "tenant", Value: m.TenantID},
		logging.Field{Key: "marketplace", Value: m.Slug},
		logging.Field{Key: "path", Value: path},
		logging.Field{Key: "error", Value: err.Error()},
	)
}
