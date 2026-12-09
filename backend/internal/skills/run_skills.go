package skills

import (
	"context"
	"net/http"
	"slices"

	"github.com/runkora/kora/backend/internal/platform/api"
)

// The run resolution API (docs/adr/2026-11-26-skill-bundles.md, Decision 5).

// SkillUnavailable marks a skill whose Marketplace could not be read for a run.
const SkillUnavailable = "marketplace_unavailable"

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
// folder to its content, SKILL.md included. A skill whose Marketplace cannot
// be read carries Error and no files.
type RunSkill struct {
	Marketplace string            `json:"marketplace"`
	Path        string            `json:"path"`
	Name        string            `json:"name,omitempty"`
	Commit      string            `json:"commit,omitempty"`
	Bundles     []string          `json:"bundles"`
	Files       map[string]string `json:"files,omitempty"`
	Error       string            `json:"error,omitempty"`
}

// ResolveRun resolves the bundles of a run to their skills. A missing bundle,
// a removed Marketplace and a skill the Marketplace no longer serves are left out.
func (s *BundleService) ResolveRun(ctx context.Context, tenantID string, slugs []string) (RunSkillsResponse, error) {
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

// resolveRun reads every file of each ref at its Marketplace's served commit,
// from the cache or else from GitHub. A ref whose Marketplace or skill read
// fails is marked SkillUnavailable. Redis failing fails the call.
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
				out[ref] = RunSkill{Marketplace: ref.Marketplace, Path: ref.Path, Error: SkillUnavailable}
			}
			continue
		}
		head := indexes[i].head
		for _, indexed := range indexes[i].index {
			ref := SkillRef{Marketplace: m.Slug, Path: indexed.Path}
			if !slices.Contains(byMarketplace[m.Slug], ref) {
				continue
			}
			content, err := s.bundledContent(ctx, m, head, indexed)
			switch {
			case err != nil && !isMarketplaceFailure(err):
				return nil, err
			case err != nil:
				s.logBundleFailure(ctx, "failed to read a skill for a run", m, indexed.Path, err)
				out[ref] = RunSkill{Marketplace: m.Slug, Path: indexed.Path, Name: indexed.Name, Error: SkillUnavailable}
			default:
				files := map[string]string{skillFileName: content.Content}
				for path, body := range content.Files {
					files[path] = body
				}
				out[ref] = RunSkill{Marketplace: m.Slug, Path: indexed.Path, Name: indexed.Name, Commit: head.SHA, Files: files}
			}
		}
	}
	return out, nil
}

// bundledContent is every file of a bundled skill at head, from the cache or a
// shared fill against the bundle budget.
func (s *Service) bundledContent(ctx context.Context, m *Marketplace, head marketplaceHead, skill indexedSkill) (skillContent, error) {
	cached, ok, err := s.cache.GetSkill(ctx, m, head.SHA, skill.Path)
	if err != nil {
		return skillContent{}, err
	}
	if ok && cached.Limits == head.Limits {
		return cached, nil
	}
	return s.fillShared(ctx, m, head, skill, true)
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
