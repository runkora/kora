package skills

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/runkora/kora/backend/internal/platform/api"
	skillsclient "github.com/runkora/kora/backend/internal/platform/clients/skills"
	"github.com/runkora/kora/backend/internal/platform/declarative/v1alpha1"
	"github.com/runkora/kora/backend/internal/platform/logging"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token"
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
// skills, and each distinct skill once with its manifest.
type RunSkillsResponse struct {
	Bundles []RunBundle `json:"bundles"`
	Skills  []RunSkill  `json:"skills"`
}

// RunBundle is one bundle a run starts with and the skills of it that resolved.
type RunBundle = skillsclient.RunBundle

// RunSkill is one skill a run starts with. Files is its manifest: each file of
// the skill folder, SKILL.md first, with its size, mode and Git blob SHA. A
// skill not delivered carries Error and no files.
type RunSkill struct {
	Marketplace string         `json:"marketplace"`
	Path        string         `json:"path"`
	Name        string         `json:"name,omitempty"`
	Commit      string         `json:"commit,omitempty"`
	Bundles     []string       `json:"bundles"`
	Files       []manifestFile `json:"files,omitempty"`
	Error       string         `json:"error,omitempty"`
}

// ServeRun resolves the bundles of a run and passes the result to write within
// one of runResolutions slots, so the response is held in memory by at most
// that many requests at once.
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
	all, err := s.store.BundlesBySlug(ctx, tenantID, slugs)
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
	for ref, skill := range out {
		if skill.Error == "" {
			skill.Files = manifests[ref].Files
			out[ref] = skill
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

// BlobsRequest is the body of POST /internal/v1/blobs: the bundles a run
// starts with and, per skill of them, the commit and folder its manifest was
// resolved at and the blob SHAs wanted. A skill may want no SHAs: the request
// still checks the run may use it.
type BlobsRequest = skillsclient.BlobsRequest

// BlobSkill names the files wanted of one skill by blob SHA.
type BlobSkill = skillsclient.BlobSkill

// BlobsResponse maps each requested blob SHA to its content.
type BlobsResponse struct {
	Blobs map[string]string `json:"blobs"`
}

var (
	// ErrBlobsTooLarge is a blob request past runSkillBytes, maxBlobSkills or
	// the bundles one agent holds.
	ErrBlobsTooLarge = errors.New("the request names more files, skills or bundles than one run holds")
	// ErrInvalidBlobsRequest is a blob request that names one skill at one commit twice.
	ErrInvalidBlobsRequest = errors.New("the request names a skill twice")
	// ErrBundleForbidden is a blob request naming a bundle the caller may not use.
	ErrBundleForbidden = errors.New("the agent may not use this skill bundle")
)

const (
	// A run may need multiple requests.
	maxBlobSkills = skillsclient.MaxBlobSkills
	// maxBlobsBody bounds the body of a blob request.
	maxBlobsBody = skillsclient.MaxBlobsBody
)

// checkBlobsRequest refuses a request past maxBlobSkills or the bundles one
// agent holds, or that names one skill at one commit twice.
func checkBlobsRequest(req BlobsRequest) error {
	if len(req.Skills) > maxBlobSkills || len(req.Bundles) > v1alpha1.MaxAgentBundles {
		return fmt.Errorf("%w: %d skills, %d bundles", ErrBlobsTooLarge, len(req.Skills), len(req.Bundles))
	}
	seen := map[[3]string]bool{}
	for _, want := range req.Skills {
		key := [3]string{want.Marketplace, want.Commit, want.Path}
		if seen[key] {
			return fmt.Errorf("%w: %s at %s", ErrInvalidBlobsRequest, want.Path, want.Commit)
		}
		seen[key] = true
	}
	return nil
}

// blobs returns the content of each SHA req names of the tenant. A SHA is
// served only when the tenant's manifest of that skill at that commit lists
// it; any other, another tenant's included, is ErrFileNotFound. A Marketplace
// that fails closed fails the request. The files together stay within limit.
func (s *Service) blobs(ctx context.Context, tenantID string, req BlobsRequest, limit int64) (map[string]string, error) {
	if err := checkBlobsRequest(req); err != nil {
		return nil, err
	}
	out := map[string]string{}
	checked := map[string]bool{}
	var total int64
	for _, want := range req.Skills {
		m, ok := s.registry.Find(tenantID, want.Marketplace)
		if !ok {
			return nil, ErrFileNotFound
		}
		if !checked[m.Slug] {
			if _, err := s.head(ctx, m); err != nil {
				return nil, err
			}
			checked[m.Slug] = true
		}
		files, err := s.listedFiles(ctx, m, want)
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			if total += f.Size; over(total, limit) {
				return nil, ErrBlobsTooLarge
			}
		}
		contents, errs, err := s.readFiles(ctx, m, files)
		if err != nil {
			return nil, err
		}
		for i, f := range files {
			if errs[i] != nil {
				return nil, errs[i]
			}
			out[f.SHA] = contents[i]
		}
	}
	return out, nil
}

// listedFiles returns the files want names, each of which the tenant's
// manifest of that skill at that commit must list.
func (s *Service) listedFiles(ctx context.Context, m *Marketplace, want BlobSkill) ([]manifestFile, error) {
	manifests, err := s.cache.GetManifests(ctx, m, want.Commit, []string{want.Path})
	if err != nil {
		return nil, err
	}
	if manifests[0] == nil {
		return nil, fmt.Errorf("%w: no manifest of %s at %s", ErrFileNotFound, want.Path, want.Commit)
	}
	listed := map[string]manifestFile{}
	for _, f := range manifests[0].Files {
		listed[f.SHA] = f
	}
	files := make([]manifestFile, 0, len(want.SHAs))
	for _, sha := range want.SHAs {
		f, ok := listed[sha]
		if !ok {
			return nil, fmt.Errorf("%w: %s is not in the manifest", ErrFileNotFound, sha)
		}
		files = append(files, f)
	}
	return files, nil
}

// ServeBlobs reads the files req names of the tenant and passes them to write
// within one of runResolutions slots, so at most that many requests hold
// their files at once. The caller has checked the run may use each bundle req
// names; a skill none of them holds is ErrFileNotFound.
func (s *BundleService) ServeBlobs(ctx context.Context, tenantID string, req BlobsRequest, write func(BlobsResponse)) error {
	if s.runSlots != nil {
		if err := s.runSlots.Acquire(ctx, 1); err != nil {
			return err
		}
		defer s.runSlots.Release(1)
	}
	if err := s.checkHeld(ctx, tenantID, req); err != nil {
		return err
	}
	blobs, err := s.catalog.blobs(ctx, tenantID, req, s.runs.SkillBytes)
	if err != nil {
		return err
	}
	write(BlobsResponse{Blobs: blobs})
	return nil
}

// checkHeld refuses a skill that no bundle req names holds.
func (s *BundleService) checkHeld(ctx context.Context, tenantID string, req BlobsRequest) error {
	all, err := s.store.BundlesBySlug(ctx, tenantID, req.Bundles)
	if err != nil {
		return err
	}
	held := map[SkillRef]bool{}
	for _, b := range all {
		if slices.Contains(req.Bundles, b.Slug) {
			for _, ref := range b.Skills {
				held[ref] = true
			}
		}
	}
	for _, want := range req.Skills {
		if !held[SkillRef{Marketplace: want.Marketplace, Path: want.Path}] {
			return fmt.Errorf("%w: no bundle of the request holds %s", ErrFileNotFound, want.Path)
		}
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

// blobServer reads the files of a run's skills. *BundleService implements it.
type blobServer interface {
	ServeBlobs(ctx context.Context, tenantID string, req BlobsRequest, write func(BlobsResponse)) error
}

// BlobController serves POST /internal/v1/blobs to session-manager at a run's
// start. It verifies the platform token the agent pod's identity-proxy
// injects, admits only an agent principal, and checks skills:bundle:<slug>:use
// for each bundle the request names, as the tool-gateway checks an MCP tool's
// scope. The tenant comes from the token, never the request.
type BlobController struct {
	blobs      blobServer
	eval       policy.Evaluator
	middleware mw.MiddlewareHandler
	logger     logging.Logger
}

// NewBlobController verifies the platform token and any delegation with
// verifier and revoked, and checks bundle scopes with eval.
func NewBlobController(blobs blobServer, verifier *token.Verifier, eval policy.Evaluator, revoked mw.RevocationChecker, logger logging.Logger) *BlobController {
	return &BlobController{
		blobs: blobs,
		eval:  eval,
		middleware: mw.MiddlewareChain(
			mw.AuthMiddlewareWithRevocation(verifier, revoked, logger),
			mw.DelegationMiddlewareWithBlocklist(logger, verifier, revoked),
		),
		logger: logger,
	}
}

// GroupedBy leaves paths explicit in Boot.
func (c *BlobController) GroupedBy() string { return "" }

// Middleware verifies the platform token and the run's delegation.
func (c *BlobController) Middleware() mw.MiddlewareHandler { return c.middleware }

// Boot registers the blob route.
func (c *BlobController) Boot(mux *api.Mux) {
	mux.Handle("POST "+blobsPath, c.handleBlobs)
}

func (c *BlobController) handleBlobs(w http.ResponseWriter, r *http.Request) {
	claims, ok := token.ClaimsFromContext(r.Context())
	if !ok || claims.Kora.PrincipalType != token.PrincipalTypeAgent || claims.Kora.TenantID == "" {
		api.ErrorResponse(r.Context(), w, c.logger, api.ForbiddenError(api.ErrCodeForbidden, "Only an agent reads skill files.", nil), nil)
		return
	}
	var req BlobsRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxBlobsBody)
	if !api.DecodeJSON(r.Context(), r, w, c.logger, &req) {
		return
	}
	err := checkBlobsRequest(req)
	if err == nil {
		err = c.authorize(r.Context(), claims, req.Bundles)
	}
	if err == nil {
		err = c.blobs.ServeBlobs(r.Context(), claims.Kora.TenantID, req, func(out BlobsResponse) {
			api.JSON(r.Context(), w, c.logger, http.StatusOK, out)
		})
	}
	if err != nil {
		respondError(w, r, c.logger, err)
	}
}

func (c *BlobController) bundleCheck(ctx context.Context, claims *token.PlatformClaims, slug string) policy.CheckInput {
	return policy.CheckInput{
		Claims:       claims,
		Delegation:   policy.DelegationFromContext(ctx),
		ResourceType: "skills",
		PathSegments: []string{"bundle", slug},
		Action:       "use",
		RunID:        mw.RunIDFromContext(ctx),
	}
}

// authorize checks skills:bundle:<slug>:use for each bundle. A delegated run
// holds a bundle only when its delegator does too.
func (c *BlobController) authorize(ctx context.Context, claims *token.PlatformClaims, bundles []string) error {
	for _, slug := range bundles {
		res, err := c.eval.Check(ctx, c.bundleCheck(ctx, claims, slug))
		if err != nil {
			return fmt.Errorf("check skill bundle %s: %w", slug, err)
		}
		if !res.Allow {
			// A new grant may not be in the cached bundle yet: refresh once and re-check.
			if r, ok := c.eval.(policy.Refresher); ok {
				if rerr := r.Refresh(ctx, claims.Kora.TenantID); rerr != nil {
					c.logger.Warn(ctx, "policy refresh after bundle denial failed",
						logging.Field{Key: "error", Value: rerr.Error()})
				} else if res, err = c.eval.Check(ctx, c.bundleCheck(ctx, claims, slug)); err != nil {
					return fmt.Errorf("check skill bundle %s: %w", slug, err)
				}
			}
		}
		if !res.Allow {
			return fmt.Errorf("%w: %s (%s)", ErrBundleForbidden, slug, res.Reason)
		}
	}
	return nil
}
