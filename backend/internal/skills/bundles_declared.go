package skills

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/declarative/v1alpha1"
)

// declaredBundleStore is the repository surface the SkillBundle applier uses.
type declaredBundleStore interface {
	GetBundle(ctx context.Context, tenantID, slug string) (*Bundle, error)
	PutDeclaredBundle(ctx context.Context, b Bundle) (*Bundle, error)
	DeleteDeclaredBundle(ctx context.Context, tenantID, slug string) error
	ListDeclaredBundles(ctx context.Context, tenantID string) ([]declarative.Declared, error)
}

// bundleFiller fills the skills a bundle adds. *Service implements it.
type bundleFiller interface {
	fillBundled(ctx context.Context, tenantID string, refs []SkillRef)
}

// BundleApplier projects SkillBundle resources into skill_bundles
// (docs/adr/2026-10-24-declarative-resources.md).
type BundleApplier struct {
	store    declaredBundleStore
	registry marketplaceFinder
	filler   bundleFiller
	// background runs the fill after the apply. Tests run it in place.
	background func(func())
}

// NewBundleApplier returns the declarative.Applier for KindSkillBundles.
func NewBundleApplier(store declaredBundleStore, registry marketplaceFinder, filler bundleFiller) *BundleApplier {
	return &BundleApplier{store: store, registry: registry, filler: filler, background: func(f func()) { go f() }}
}

// Apply creates or updates the bundle named item.Name and fills the skills it
// adds. A Marketplace skills-service does not serve yet leaves it Pending.
func (a *BundleApplier) Apply(ctx context.Context, item declarative.Item) (declarative.Result, error) {
	var spec v1alpha1.SkillBundleSpec
	if err := json.Unmarshal(item.Spec, &spec); err != nil {
		return invalid(fmt.Errorf("decode spec: %w", err)), nil
	}
	b := Bundle{
		TenantID: item.TenantID, Slug: item.Name, Name: spec.Name, Description: spec.Description, Skills: []SkillRef{},
		Source: declarative.SourceCRD, ResourceUID: item.UID, ResourceGeneration: item.Generation, Repository: item.Repository,
	}
	for _, s := range spec.Skills {
		b.Skills = append(b.Skills, SkillRef{Marketplace: s.Marketplace, Path: s.Path})
	}
	if err := validateBundle(b); err != nil {
		return invalid(err), nil
	}
	// The operator checked the SkillMarketplace resources; the mounted registry
	// can lag behind them, so the operator applies the bundle again.
	if err := checkMarketplaces(a.registry, b.TenantID, b.Skills); err != nil {
		return declarative.Result{Outcome: declarative.OutcomePending, Message: err.Error()}, nil
	}
	row, err := a.store.GetBundle(ctx, b.TenantID, b.Slug)
	if err != nil && !errors.Is(err, ErrBundleNotFound) {
		return declarative.Result{}, fmt.Errorf("get skill bundle %q: %w", b.Slug, err)
	}
	if row != nil && row.Source != declarative.SourceCRD {
		return nameConflict(b.Slug), nil
	}
	if row != nil && sameDeclared(*row, b) {
		return projected(row.ID), nil
	}
	put, err := a.store.PutDeclaredBundle(ctx, b)
	if err != nil {
		return declarative.Result{}, fmt.Errorf("apply skill bundle %q: %w", b.Slug, err)
	}
	if put == nil {
		return nameConflict(b.Slug), nil
	}
	var before []SkillRef
	if row != nil {
		before = row.Skills
	}
	if added := addedRefs(before, put.Skills); len(added) > 0 {
		fillCtx := context.WithoutCancel(ctx)
		a.background(func() { a.filler.fillBundled(fillCtx, b.TenantID, added) })
	}
	return projected(put.ID), nil
}

// Delete deletes the declared bundle. A bundle built through the API stays.
func (a *BundleApplier) Delete(ctx context.Context, tenantID, name string) error {
	return a.store.DeleteDeclaredBundle(ctx, tenantID, name)
}

// List returns the tenant's declared bundles.
func (a *BundleApplier) List(ctx context.Context, tenantID string) ([]declarative.Declared, error) {
	return a.store.ListDeclaredBundles(ctx, tenantID)
}

// sameDeclared reports whether row already holds the declared fields of b.
func sameDeclared(row, b Bundle) bool {
	return row.ResourceUID == b.ResourceUID && row.ResourceGeneration == b.ResourceGeneration && row.Repository == b.Repository &&
		row.Name == b.Name && row.Description == b.Description && slices.Equal(row.Skills, b.Skills)
}

func projected(id string) declarative.Result {
	return declarative.Result{Outcome: declarative.OutcomeProjected, ID: id, Ready: true}
}

func invalid(err error) declarative.Result {
	return declarative.Result{Outcome: declarative.OutcomeInvalid, Message: err.Error()}
}

func nameConflict(slug string) declarative.Result {
	return declarative.Result{Outcome: declarative.OutcomeNameConflict, Message: fmt.Sprintf("a skill bundle named %q was created through the API", slug)}
}
