package skills

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/logging"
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

// ServeRun resolves the bundles of a run and passes the result to write
// within one of runResolutions slots, so the response is held in memory by at
// most that many requests at once.
func (s *BundleService) ServeRun(ctx context.Context, tenantID string, slugs []string, write func(RunSkillsResponse)) error {
	if s.runSlots != nil {
		if err := s.runSlots.Acquire(ctx, 1); err != nil {
			return err
		}
		defer s.runSlots.Release(1)
	}
	out, err := s.ResolveRun(ctx, tenantID, slugs)
	if err != nil {
		return err
	}
	write(out)
	return nil
}

// ResolveRun resolves the bundles of a run to their skills. A missing bundle,
// a removed Marketplace and a skill the Marketplace no longer serves are left out.
// Skills count against runSkillBytes in bundle then skill order.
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
	resolved, err := s.catalog.resolveRun(ctx, tenantID, refs, s.runs.SkillBytes)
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

// errManifestMissing is a skill whose manifest was evicted before its commit's summaries.
var errManifestMissing = errors.New("skill manifest not cached")

// resolveRun reads every file of each ref at its Marketplace's served commit,
// from the cache or else from GitHub. A ref whose Marketplace or own read
// fails is marked marketplace_unavailable or skill_unavailable. Sizes come from
// the manifests, so a ref that would take the run past limit bytes, in refs
// order, is too_large before any file is read. Redis failing fails the call.
func (s *Service) resolveRun(ctx context.Context, tenantID string, refs []SkillRef, limit int64) (map[SkillRef]RunSkill, error) {
	ms, byMarketplace := s.bundleMarketplaces(tenantID, refs)
	indexes, errs := s.readIndexes(ctx, ms)
	out := make(map[SkillRef]RunSkill, len(refs))
	manifests := make(map[SkillRef]*skillManifest, len(refs))
	for i, m := range ms {
		var paths []string
		var got []*skillManifest
		if errs[i] == nil {
			for _, ref := range byMarketplace[m.Slug] {
				if _, ok := indexes[i].cat.find(ref.Path); ok {
					paths = append(paths, ref.Path)
				}
			}
			indexes[i], got, errs[i] = s.readManifests(ctx, m, indexes[i], paths)
		}
		if err := errs[i]; err != nil {
			if !isMarketplaceFailure(err) {
				return nil, err
			}
			for _, ref := range byMarketplace[m.Slug] {
				out[ref] = RunSkill{Marketplace: ref.Marketplace, Path: ref.Path, Error: skillMarketplaceUnavailable}
			}
			continue
		}
		for j, p := range paths {
			ref := SkillRef{Marketplace: m.Slug, Path: p}
			summary, _ := indexes[i].cat.find(p)
			out[ref] = RunSkill{Marketplace: m.Slug, Path: p, Name: summary.Name, Commit: indexes[i].head.SHA}
			manifests[ref] = got[j]
		}
	}

	s.capRun(ctx, tenantID, refs, manifests, limit, out)
	for i, m := range ms {
		if errs[i] == nil {
			if err := s.loadRunFiles(ctx, m, indexes[i].head.SHA, byMarketplace[m.Slug], manifests, out); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// capRun marks, in refs order, each resolved skill whose manifest is missing
// skill_unavailable and each that would take the run past limit bytes too_large.
func (s *Service) capRun(ctx context.Context, tenantID string, refs []SkillRef, manifests map[SkillRef]*skillManifest, limit int64, out map[SkillRef]RunSkill) {
	var total int64
	for _, ref := range refs {
		skill, ok := out[ref]
		if !ok || skill.Error != "" {
			continue
		}
		switch man := manifests[ref]; {
		case man == nil:
			s.logger.Warn(ctx, "failed to read a skill for a run", logging.Field{Key: "tenant", Value: tenantID},
				logging.Field{Key: "marketplace", Value: ref.Marketplace}, logging.Field{Key: "path", Value: ref.Path},
				logging.Field{Key: "error", Value: errManifestMissing.Error()})
			skill.Commit, skill.Error = "", skillUnavailable
		case over(total+man.size(), limit):
			skill.Commit, skill.Error = "", skillTooLarge
		default:
			total += man.size()
			continue
		}
		out[ref] = skill
	}
}

// loadRunFiles reads the files of each delivered skill of refs, all of m's in
// one read, into out. A skill one of whose files cannot be read is marked
// skill_unavailable; a file that is gone or not text is left out.
func (s *Service) loadRunFiles(ctx context.Context, m *Marketplace, sha string, refs []SkillRef, manifests map[SkillRef]*skillManifest, out map[SkillRef]RunSkill) error {
	var files []skillFile
	var owners []SkillRef
	for _, ref := range refs {
		if skill, ok := out[ref]; ok && skill.Error == "" {
			for _, f := range manifests[ref].Files {
				files = append(files, skillFile{skill: ref.Path, manifestFile: f})
				owners = append(owners, ref)
			}
			skill.Files = map[string]string{skillFileName: manifests[ref].Content}
			out[ref] = skill
		}
	}
	contents, errs, err := s.readFiles(ctx, m, sha, files, true)
	if err != nil {
		return err
	}
	for i, f := range files {
		skill := out[owners[i]]
		switch {
		case skill.Error != "", errors.Is(errs[i], ErrFileNotFound):
		case errs[i] != nil:
			s.logBundleFailure(ctx, "failed to read a skill for a run", m, f.skill, errs[i])
			skill.Commit, skill.Files, skill.Executable, skill.Error = "", nil, nil, skillUnavailable
		default:
			skill.Files[f.Path] = contents[i]
			if f.Executable {
				skill.Executable = append(skill.Executable, f.Path)
			}
		}
		out[owners[i]] = skill
	}
	return nil
}

// runSkillResolver resolves a run's bundles. *BundleService implements it.
type runSkillResolver interface {
	ServeRun(ctx context.Context, tenantID string, slugs []string, write func(RunSkillsResponse)) error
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
	err := c.runs.ServeRun(r.Context(), req.TenantID, req.Bundles, func(out RunSkillsResponse) {
		api.JSON(r.Context(), w, c.logger, http.StatusOK, out)
	})
	if err != nil {
		respondError(w, r, c.logger, err)
	}
}
