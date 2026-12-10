package skills

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/runkora/kora/backend/internal/platform/api"
)

// The run resolution API (docs/adr/2026-11-26-skill-bundles.md, Decision 5).

// Why a skill is not delivered to a run: its Marketplace could not be read, its
// own files could not be read, or it would take the run past runSkillBytes.
const (
	skillMarketplaceUnavailable = codeMarketplaceUnavailable
	skillUnavailable            = "skill_unavailable"
	skillTooLarge               = "too_large"
)

// RunSkillsRequest is the body of POST /internal/v1/runs/skills.
type RunSkillsRequest struct {
	TenantID string   `json:"tenant_id"`
	Bundles  []string `json:"bundles"`
}

// RunSkillsResponse lists each bundle of the request that exists, with its
// skills, and each distinct skill once with its content.
type RunSkillsResponse struct {
	Bundles []RunBundle `json:"bundles"`
	Skills  []RunSkill  `json:"skills"`
}

// RunBundle is one bundle a run starts with and the skills of it that resolved.
type RunBundle struct {
	Slug   string     `json:"slug"`
	Name   string     `json:"name"`
	Skills []SkillRef `json:"skills"`
}

// RunSkill is one skill a run starts with. Files maps each path in the skill
// folder to its content, SKILL.md included, and Executable lists the paths
// with mode 100755. A skill not delivered carries Error and no files.
type RunSkill struct {
	Marketplace string            `json:"marketplace"`
	Path        string            `json:"path"`
	Name        string            `json:"name,omitempty"`
	Commit      string            `json:"commit,omitempty"`
	Bundles     []string          `json:"bundles"`
	Files       map[string]string `json:"files,omitempty"`
	Executable  []string          `json:"executable,omitempty"`
	Error       string            `json:"error,omitempty"`
}

// size is the uncompressed bytes of the skill's files.
func (s RunSkill) size() int64 {
	var n int64
	for _, body := range s.Files {
		n += int64(len(body))
	}
	return n
}

// ResolveRun resolves the bundles of a run to their skills. A missing bundle,
// a removed Marketplace and a skill the Marketplace no longer serves are left out.
// Skills count against runSkillBytes in bundle then skill order.
func (s *BundleService) ResolveRun(ctx context.Context, tenantID string, slugs []string) (RunSkillsResponse, error) {
	if s.runSlots != nil {
		if err := s.runSlots.Acquire(ctx, 1); err != nil {
			return RunSkillsResponse{}, err
		}
		defer s.runSlots.Release(1)
	}
	all, err := s.store.ListBundles(ctx, tenantID)
	if err != nil {
		return RunSkillsResponse{}, err
	}
	var bundles []Bundle
	for _, slug := range slugs {
		if i := slices.IndexFunc(all, func(b Bundle) bool { return b.Slug == slug }); i >= 0 && !slices.ContainsFunc(bundles, func(b Bundle) bool { return b.Slug == slug }) {
			bundles = append(bundles, all[i])
		}
	}
	var refs []SkillRef
	holders := map[SkillRef][]string{}
	for _, b := range bundles {
		for _, ref := range b.Skills {
			if holders[ref] == nil {
				refs = append(refs, ref)
			}
			holders[ref] = append(holders[ref], b.Slug)
		}
	}
	resolved, err := s.catalog.resolveRun(ctx, tenantID, refs)
	if err != nil {
		return RunSkillsResponse{}, err
	}
	s.capRunSkills(refs, resolved)
	out := RunSkillsResponse{Bundles: []RunBundle{}, Skills: []RunSkill{}}
	for _, ref := range refs {
		if skill, ok := resolved[ref]; ok {
			skill.Bundles = holders[ref]
			out.Skills = append(out.Skills, skill)
		}
	}
	for _, b := range bundles {
		rb := RunBundle{Slug: b.Slug, Name: b.Name, Skills: []SkillRef{}}
		for _, ref := range b.Skills {
			if _, ok := resolved[ref]; ok {
				rb.Skills = append(rb.Skills, ref)
			}
		}
		out.Bundles = append(out.Bundles, rb)
	}
	return out, nil
}

// capRunSkills marks too_large each skill, in refs order, that would take the run past runSkillBytes.
func (s *BundleService) capRunSkills(refs []SkillRef, resolved map[SkillRef]RunSkill) {
	var total int64
	for _, ref := range refs {
		skill, ok := resolved[ref]
		if !ok || skill.Error != "" {
			continue
		}
		if size := skill.size(); over(total+size, s.runs.SkillBytes) {
			skill.Files, skill.Executable, skill.Error = nil, nil, skillTooLarge
			resolved[ref] = skill
		} else {
			total += size
		}
	}
}

// resolveRun reads every file of each ref at its Marketplace's served commit,
// from the cache or else from GitHub. A ref whose Marketplace or own read fails
// is marked marketplace_unavailable or skill_unavailable. Redis failing fails the call.
func (s *Service) resolveRun(ctx context.Context, tenantID string, refs []SkillRef) (map[SkillRef]RunSkill, error) {
	ms, byMarketplace := s.bundleMarketplaces(tenantID, refs)
	indexes, errs := s.readIndexes(ctx, ms, false)
	out := make(map[SkillRef]RunSkill, len(refs))
	for i, m := range ms {
		if err := errs[i]; err != nil {
			if !isMarketplaceFailure(err) {
				return nil, err
			}
			for _, ref := range byMarketplace[m.Slug] {
				out[ref] = RunSkill{Marketplace: ref.Marketplace, Path: ref.Path, Error: skillMarketplaceUnavailable}
			}
			continue
		}
		head := indexes[i].head
		for _, ref := range byMarketplace[m.Slug] {
			summary, ok := indexes[i].cat.find(ref.Path)
			if !ok {
				continue
			}
			files, executable, err := s.bundledFiles(ctx, m, head.SHA, ref.Path)
			switch {
			case err != nil && !isMarketplaceFailure(err):
				return nil, err
			case err != nil:
				s.logBundleFailure(ctx, "failed to read a skill for a run", m, ref.Path, err)
				out[ref] = RunSkill{Marketplace: m.Slug, Path: ref.Path, Name: summary.Name, Error: skillUnavailable}
			default:
				out[ref] = RunSkill{Marketplace: m.Slug, Path: ref.Path, Name: summary.Name, Commit: head.SHA, Files: files, Executable: executable}
			}
		}
	}
	return out, nil
}

// errManifestMissing is a skill whose manifest was evicted before its commit's summaries.
var errManifestMissing = errors.New("skill manifest not cached")

// bundledFiles is every file of a bundled skill at commit sha, SKILL.md
// included, and the executable ones, from the cache or a shared fill against
// the bundle budget.
func (s *Service) bundledFiles(ctx context.Context, m *Marketplace, sha, path string) (map[string]string, []string, error) {
	manifests, err := s.cache.GetManifests(ctx, m, sha, []string{path})
	if err != nil {
		return nil, nil, err
	}
	man := manifests[0]
	if man == nil {
		return nil, nil, errManifestMissing
	}
	files, err := s.readFiles(ctx, m, sha, path, man.Files, true)
	if err != nil {
		return nil, nil, err
	}
	files[skillFileName] = man.Content
	var executable []string
	for _, f := range man.Files {
		if _, ok := files[f.Path]; ok && f.Executable {
			executable = append(executable, f.Path)
		}
	}
	return files, executable, nil
}

// runSkillResolver resolves a run's bundles. *BundleService implements it.
type runSkillResolver interface {
	ResolveRun(ctx context.Context, tenantID string, slugs []string) (RunSkillsResponse, error)
}

// handleRunSkills resolves the bundles of a run that kora-agents is starting.
func (c *InternalController) handleRunSkills(w http.ResponseWriter, r *http.Request) {
	var req RunSkillsRequest
	if !api.DecodeJSON(r.Context(), r, w, c.logger, &req) {
		return
	}
	if req.TenantID == "" {
		api.ErrorResponse(r.Context(), w, c.logger, api.ValidationError(api.ErrCodeMissingField, "tenant_id is required.", nil), nil)
		return
	}
	out, err := c.runs.ResolveRun(r.Context(), req.TenantID, req.Bundles)
	if err != nil {
		respondError(w, r, c.logger, err)
		return
	}
	api.JSON(r.Context(), w, c.logger, http.StatusOK, out)
}
