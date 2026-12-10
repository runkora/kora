package skills

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"time"
	"unicode/utf8"

	"golang.org/x/sync/semaphore"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// Bundle limits. The SkillBundle CRD carries the same ones.
const (
	maxBundleName        = 100
	maxBundleDescription = 500
	maxBundleSkills      = 50
)

// slugPattern is a DNS label, so a slug can also be a SkillBundle's metadata.name.
var slugPattern = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

// SkillRef names one skill by its Marketplace slug and folder path.
type SkillRef struct {
	Marketplace string `json:"marketplace"`
	Path        string `json:"path"`
}

// Bundle is one row of skill_bundles.
type Bundle struct {
	ID                 string
	TenantID           string
	Slug               string
	Name               string
	Description        string
	Skills             []SkillRef
	Source             string
	ResourceUID        string
	ResourceGeneration int64
	Repository         string
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// BundleSkill is one skill of a bundle as the API returns it. Skill and Commit
// are empty while the skill's Marketplace cannot be read.
type BundleSkill struct {
	Marketplace string        `json:"marketplace"`
	Path        string        `json:"path"`
	Skill       *SkillSummary `json:"skill"`
	Repository  string        `json:"repository"`
	Ref         string        `json:"ref"`
	Commit      string        `json:"commit"`
}

// BundleView is a bundle in the API. Failures lists the Marketplaces whose
// skills could not be described.
type BundleView struct {
	ID          string               `json:"id"`
	Slug        string               `json:"slug"`
	Name        string               `json:"name"`
	Description string               `json:"description"`
	Skills      []BundleSkill        `json:"skills"`
	Source      string               `json:"source"`
	Repository  string               `json:"repository,omitempty"`
	CreatedAt   time.Time            `json:"createdAt"`
	UpdatedAt   time.Time            `json:"updatedAt"`
	Failures    []MarketplaceFailure `json:"failures,omitempty"`
}

// ListBundlesResponse is the response of GET /v1/bundles.
type ListBundlesResponse struct {
	Bundles  []BundleView         `json:"bundles"`
	Failures []MarketplaceFailure `json:"failures,omitempty"`
}

// CreateBundleRequest is the body of POST /v1/bundles.
type CreateBundleRequest struct {
	Slug        string     `json:"slug"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Skills      []SkillRef `json:"skills"`
}

// UpdateBundleRequest is the body of PATCH /v1/bundles/{slug}. A nil field is
// left unchanged. A replacement and a membership edit are mutually exclusive.
type UpdateBundleRequest struct {
	Name         *string     `json:"name"`
	Description  *string     `json:"description"`
	Skills       *[]SkillRef `json:"skills"`
	AddSkills    []SkillRef  `json:"add_skills,omitempty"`
	RemoveSkills []SkillRef  `json:"remove_skills,omitempty"`
}

// bundleStore is the repository surface the bundle service uses.
type bundleStore interface {
	ListBundles(ctx context.Context, tenantID string) ([]Bundle, error)
	GetBundle(ctx context.Context, tenantID, slug string) (*Bundle, error)
	CreateBundle(ctx context.Context, b Bundle) (*Bundle, error)
	UpdateBundle(ctx context.Context, tenantID, slug string, apply func(*Bundle) error) (*Bundle, error)
	DeleteBundle(ctx context.Context, tenantID, slug string) error
}

// bundleCatalog describes, fills and resolves the skills bundles reference. *Service implements it.
type bundleCatalog interface {
	describe(ctx context.Context, tenantID string, refs []SkillRef) (map[SkillRef]BundleSkill, []failedMarketplace, error)
	fillBundled(ctx context.Context, tenantID string, refs []SkillRef)
	resolveRun(ctx context.Context, tenantID string, refs []SkillRef, limit int64) (map[SkillRef]RunSkill, error)
}

// BundleService serves a tenant's skill bundles.
type BundleService struct {
	store    bundleStore
	registry marketplaceFinder
	catalog  bundleCatalog
	logger   logging.Logger
	runs     RunLimits
	// runSlots bounds concurrent run resolutions; nil is no bound.
	runSlots *semaphore.Weighted
	// background runs the fill after a write. Tests run it in place.
	background func(func())
}

// RunLimits bound the run resolution API. Zero is no cap.
type RunLimits struct {
	// SkillBytes caps the file bytes of the skills one run starts with.
	SkillBytes int64
	// Resolutions caps concurrent resolutions, so a burst of run starts queues
	// instead of holding every response in memory at once.
	Resolutions int64
}

// NewBundleService returns a BundleService that checks Marketplaces against
// registry, reads skills through catalog and resolves runs within runs.
func NewBundleService(store bundleStore, registry marketplaceFinder, catalog bundleCatalog, runs RunLimits, logger logging.Logger) *BundleService {
	s := &BundleService{store: store, registry: registry, catalog: catalog, runs: runs, logger: logger, background: func(f func()) { go f() }}
	if runs.Resolutions > 0 {
		s.runSlots = semaphore.NewWeighted(runs.Resolutions)
	}
	return s
}

// ListBundles returns the tenant's bundles in slug order with their skills.
func (s *BundleService) ListBundles(ctx context.Context, tenantID string) (ListBundlesResponse, error) {
	bundles, err := s.store.ListBundles(ctx, tenantID)
	if err != nil {
		return ListBundlesResponse{}, err
	}
	var refs []SkillRef
	for _, b := range bundles {
		refs = append(refs, b.Skills...)
	}
	described, failed, err := s.catalog.describe(ctx, tenantID, refs)
	if err != nil {
		return ListBundlesResponse{}, err
	}
	out := ListBundlesResponse{Bundles: make([]BundleView, len(bundles)), Failures: failures(failed)}
	for i, b := range bundles {
		out.Bundles[i] = view(b, described)
	}
	return out, nil
}

// GetBundle returns one bundle with its skills.
func (s *BundleService) GetBundle(ctx context.Context, tenantID, slug string) (BundleView, error) {
	b, err := s.store.GetBundle(ctx, tenantID, slug)
	if err != nil {
		return BundleView{}, err
	}
	return s.describeOne(ctx, *b)
}

// CreateBundle stores a new API bundle and fills its skills.
func (s *BundleService) CreateBundle(ctx context.Context, tenantID string, req CreateBundleRequest) (BundleView, error) {
	b := Bundle{TenantID: tenantID, Slug: req.Slug, Name: req.Name, Description: req.Description, Skills: nonNilRefs(req.Skills), Source: declarative.SourceAPI}
	if err := s.validate(b); err != nil {
		return BundleView{}, err
	}
	created, err := s.store.CreateBundle(ctx, b)
	if err != nil {
		return BundleView{}, err
	}
	s.fill(ctx, tenantID, created.Skills)
	return s.writtenView(ctx, *created), nil
}

func (req UpdateBundleRequest) validateEdits() error {
	if len(req.AddSkills) > maxBundleSkills || len(req.RemoveSkills) > maxBundleSkills {
		return fmt.Errorf("%w: too many skill edits", ErrInvalidBundle)
	}
	if req.Skills != nil && (req.AddSkills != nil || req.RemoveSkills != nil) {
		return fmt.Errorf("%w: cannot combine skills with add_skills or remove_skills", ErrInvalidBundle)
	}
	for _, ref := range req.RemoveSkills {
		if ref.Marketplace == "" || !isSkillPath(ref.Path) || slices.Contains(req.AddSkills, ref) {
			return fmt.Errorf("%w: invalid or conflicting skill removal", ErrInvalidBundle)
		}
	}
	return nil
}

// UpdateBundle changes an API bundle and fills the skills it adds. The fields
// merge under the row lock. Only the Marketplaces of added skills are checked.
// A declared bundle is refused with declarative.ErrManagedByResource.
func (s *BundleService) UpdateBundle(ctx context.Context, tenantID, slug string, req UpdateBundleRequest) (BundleView, error) {
	if err := req.validateEdits(); err != nil {
		return BundleView{}, err
	}
	var before []SkillRef
	updated, err := s.store.UpdateBundle(ctx, tenantID, slug, func(b *Bundle) error {
		before = slices.Clone(b.Skills)
		if req.Name != nil {
			b.Name = *req.Name
		}
		if req.Description != nil {
			b.Description = *req.Description
		}
		if req.Skills != nil {
			b.Skills = nonNilRefs(*req.Skills)
		} else {
			// Merge into the locked row. A catalog view can omit an absent skill.
			b.Skills = slices.DeleteFunc(slices.Clone(b.Skills), func(ref SkillRef) bool { return slices.Contains(req.RemoveSkills, ref) })
			for _, ref := range req.AddSkills {
				if !slices.Contains(b.Skills, ref) {
					b.Skills = append(b.Skills, ref)
				}
			}
		}
		if err := validateBundle(*b); err != nil {
			return err
		}
		return checkMarketplaces(s.registry, tenantID, addedRefs(before, b.Skills))
	})
	if err != nil {
		return BundleView{}, err
	}
	s.fill(ctx, tenantID, addedRefs(before, updated.Skills))
	return s.writtenView(ctx, *updated), nil
}

// writtenView describes a bundle that is already stored. A describe failure
// is logged and the skills are returned without catalog fields, so a
// committed write never answers as failed.
func (s *BundleService) writtenView(ctx context.Context, b Bundle) BundleView {
	v, err := s.describeOne(ctx, b)
	if err == nil {
		return v
	}
	s.logger.Warn(ctx, "failed to describe a written skill bundle", logging.Field{Key: "slug", Value: b.Slug}, logging.Field{Key: "error", Value: err.Error()})
	v = view(b, nil)
	for _, ref := range b.Skills {
		skill := BundleSkill{Marketplace: ref.Marketplace, Path: ref.Path}
		if m, ok := s.registry.Find(b.TenantID, ref.Marketplace); ok {
			skill.Repository, skill.Ref = m.Repository(), m.Ref
		}
		v.Skills = append(v.Skills, skill)
	}
	return v
}

// DeleteBundle deletes an API bundle. A declared bundle is refused.
func (s *BundleService) DeleteBundle(ctx context.Context, tenantID, slug string) error {
	return s.store.DeleteBundle(ctx, tenantID, slug)
}

// validate checks the fields of b and that each Marketplace exists for its tenant.
func (s *BundleService) validate(b Bundle) error {
	if err := validateBundle(b); err != nil {
		return err
	}
	return checkMarketplaces(s.registry, b.TenantID, b.Skills)
}

func (s *BundleService) describeOne(ctx context.Context, b Bundle) (BundleView, error) {
	described, failed, err := s.catalog.describe(ctx, b.TenantID, b.Skills)
	if err != nil {
		return BundleView{}, err
	}
	v := view(b, described)
	v.Failures = failures(failed)
	return v, nil
}

// fill caches refs at their served commits after the write, free of the request.
func (s *BundleService) fill(ctx context.Context, tenantID string, refs []SkillRef) {
	if len(refs) == 0 {
		return
	}
	ctx = context.WithoutCancel(ctx)
	s.background(func() { s.catalog.fillBundled(ctx, tenantID, refs) })
}

// view builds the API bundle. A skill described as absent is left out.
func view(b Bundle, described map[SkillRef]BundleSkill) BundleView {
	v := BundleView{
		ID: b.ID, Slug: b.Slug, Name: b.Name, Description: b.Description, Skills: []BundleSkill{},
		Source: b.Source, Repository: b.Repository, CreatedAt: b.CreatedAt, UpdatedAt: b.UpdatedAt,
	}
	for _, ref := range b.Skills {
		if skill, ok := described[ref]; ok {
			v.Skills = append(v.Skills, skill)
		}
	}
	return v
}

func failures(failed []failedMarketplace) []MarketplaceFailure {
	var out []MarketplaceFailure
	for _, f := range failed {
		out = append(out, MarketplaceFailure{Marketplace: f.slug, Message: failureMessage(f.err)})
	}
	return out
}

// validateBundle checks the fields of a bundle without the Marketplaces.
func validateBundle(b Bundle) error {
	switch {
	case !slugPattern.MatchString(b.Slug):
		return fmt.Errorf("%w: slug must be a lowercase DNS label of at most 63 characters", ErrInvalidBundle)
	case b.Name == "" || utf8.RuneCountInString(b.Name) > maxBundleName:
		return fmt.Errorf("%w: name must be 1 to %d characters", ErrInvalidBundle, maxBundleName)
	case utf8.RuneCountInString(b.Description) > maxBundleDescription:
		return fmt.Errorf("%w: description must be at most %d characters", ErrInvalidBundle, maxBundleDescription)
	case len(b.Skills) == 0:
		return fmt.Errorf("%w: a bundle holds at least one skill", ErrInvalidBundle)
	case len(b.Skills) > maxBundleSkills:
		return fmt.Errorf("%w: a bundle holds at most %d skills", ErrInvalidBundle, maxBundleSkills)
	}
	seen := make(map[SkillRef]bool, len(b.Skills))
	for _, ref := range b.Skills {
		if ref.Marketplace == "" || !isSkillPath(ref.Path) {
			return fmt.Errorf("%w: each skill needs a marketplace and a folder path", ErrInvalidBundle)
		}
		if seen[ref] {
			return fmt.Errorf("%w: skill %s:%s is listed twice", ErrInvalidBundle, ref.Marketplace, ref.Path)
		}
		seen[ref] = true
	}
	return nil
}

// checkMarketplaces returns ErrUnknownMarketplace for the first ref whose
// Marketplace the tenant does not have.
func checkMarketplaces(registry marketplaceFinder, tenantID string, refs []SkillRef) error {
	for _, ref := range refs {
		if _, ok := registry.Find(tenantID, ref.Marketplace); !ok {
			return fmt.Errorf("%w: %q", ErrUnknownMarketplace, ref.Marketplace)
		}
	}
	return nil
}

// addedRefs lists the refs of after that before does not hold.
func addedRefs(before, after []SkillRef) []SkillRef {
	var out []SkillRef
	for _, ref := range after {
		if !slices.Contains(before, ref) {
			out = append(out, ref)
		}
	}
	return out
}

func nonNilRefs(refs []SkillRef) []SkillRef {
	if refs == nil {
		return []SkillRef{}
	}
	return refs
}
