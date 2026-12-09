package agents

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// fakeBundleSource serves fixed bundle slugs and counts its calls.
type fakeBundleSource struct {
	slugs []string
	err   error
	calls int
}

func (f *fakeBundleSource) BundleSlugs(context.Context, string) ([]string, error) {
	f.calls++
	return f.slugs, f.err
}

func newBundleTestService(t *testing.T, src *fakeBundleSource) (*AgentTypeService, *mockRepository) {
	t.Helper()
	svc, repo := newModeTestService(t, "agents:types:write", "agents:types:read")
	svc.SetBundleSource(src)
	return svc, repo
}

func TestCreateAgentType_ChecksBundles(t *testing.T) {
	src := &fakeBundleSource{slugs: []string{"docs", "review"}}
	svc, _ := newBundleTestService(t, src)
	ctx := withTenantCtx(context.Background(), "t-1")

	at, err := svc.CreateAgentType(ctx, CreateAgentTypeRequest{Name: "Bot", Slug: "bot", Bundles: []string{"review", "docs", "review"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(at.Bundles, []string{"docs", "review"}) {
		t.Errorf("bundles = %v, want sorted and deduplicated", at.Bundles)
	}
	if _, err := svc.CreateAgentType(ctx, CreateAgentTypeRequest{Name: "Bot", Slug: "bot-2", Bundles: []string{"gone"}}); !errors.Is(err, ErrUnknownBundle) {
		t.Errorf("unknown slug = %v, want ErrUnknownBundle", err)
	}
	src.err = errors.New("down")
	if _, err := svc.CreateAgentType(ctx, CreateAgentTypeRequest{Name: "Bot", Slug: "bot-3", Bundles: []string{"docs"}}); !errors.Is(err, ErrBundlesUnavailable) {
		t.Errorf("skills-service down = %v, want ErrBundlesUnavailable", err)
	}
	calls := src.calls
	if _, err := svc.CreateAgentType(ctx, CreateAgentTypeRequest{Name: "Bot", Slug: "bot-4"}); err != nil || src.calls != calls {
		t.Errorf("no bundles = %v with %d lookups, want no lookup", err, src.calls-calls)
	}
}

// A declared write keeps its slugs unchecked: its bundles may be applied after it.
func TestCreateAgentType_DeclaredSkipsBundleCheck(t *testing.T) {
	src := &fakeBundleSource{}
	svc, _ := newBundleTestService(t, src)
	ctx := withDeclaredWrite(context.Background(), declarative.Item{TenantID: "t-1", Namespace: "kora-tenant-t-1", Name: "bot", UID: "u", Generation: 1})

	at, err := svc.CreateAgentType(ctx, CreateAgentTypeRequest{Name: "Bot", Slug: "bot", Bundles: []string{"later"}})
	if err != nil || !slices.Equal(at.Bundles, []string{"later"}) || src.calls != 0 {
		t.Errorf("declared create = %+v, %v, lookups %d", at, err, src.calls)
	}
}

func TestUpdateAgentType_Bundles(t *testing.T) {
	src := &fakeBundleSource{slugs: []string{"docs", "review"}}
	svc, repo := newBundleTestService(t, src)
	seedAgentType(t, repo, AgentType{ID: "at-1", TenantID: "t-1", Slug: "bot", GrantScopes: []string{}, Bundles: []string{"deleted", "docs"}})
	ctx := withTenantCtx(context.Background(), "t-1")

	at, err := svc.UpdateAgentType(ctx, UpdateAgentTypeRequest{ID: "at-1", Name: new("Renamed")})
	if err != nil || !slices.Equal(at.Bundles, []string{"docs"}) {
		t.Errorf("nil bundles respond %v, %v, want the live slugs", at.Bundles, err)
	}
	if stored, _ := repo.GetAgentType(ctx, "at-1"); !slices.Equal(stored.Bundles, []string{"deleted", "docs"}) {
		t.Errorf("nil bundles stored %v, want the stored slugs kept", stored.Bundles)
	}
	// A slug the agent already holds passes, even when its bundle is gone.
	if _, err = svc.UpdateAgentType(ctx, UpdateAgentTypeRequest{ID: "at-1", Bundles: &[]string{"deleted", "docs"}}); err != nil {
		t.Errorf("re-sending the stored slugs = %v", err)
	}
	if at, err = svc.UpdateAgentType(ctx, UpdateAgentTypeRequest{ID: "at-1", Bundles: &[]string{"review"}}); err != nil || !slices.Equal(at.Bundles, []string{"review"}) {
		t.Errorf("replaced bundles = %v, %v", at.Bundles, err)
	}
	if at, err = svc.UpdateAgentType(ctx, UpdateAgentTypeRequest{ID: "at-1", Bundles: &[]string{}}); err != nil || len(at.Bundles) != 0 {
		t.Errorf("cleared bundles = %v, %v", at.Bundles, err)
	}
	if _, err = svc.UpdateAgentType(ctx, UpdateAgentTypeRequest{ID: "at-1", Bundles: &[]string{"gone"}}); !errors.Is(err, ErrUnknownBundle) {
		t.Errorf("unknown slug = %v", err)
	}
}

// Reads leave out a slug with no bundle, and the bundle filter lists the agents assigned a bundle.
func TestAgentTypeReads_LiveBundles(t *testing.T) {
	src := &fakeBundleSource{slugs: []string{"docs", "review"}}
	svc, repo := newBundleTestService(t, src)
	seedAgentType(t, repo, AgentType{ID: "at-1", TenantID: "t-1", Slug: "a", Bundles: []string{"deleted", "docs"}})
	seedAgentType(t, repo, AgentType{ID: "at-2", TenantID: "t-1", Slug: "b", Bundles: []string{"review"}})
	ctx := withPrincipalCtx(context.Background(), "t-1", token.PrincipalTypeHuman, "user-1")

	got, err := svc.GetAgentType(ctx, "at-1")
	if err != nil || !slices.Equal(got.Bundles, []string{"docs"}) {
		t.Errorf("get = %v, %v, want the deleted slug left out", got.Bundles, err)
	}
	byBundle, err := svc.ListAgentTypesByBundle(ctx, "review")
	if err != nil || len(byBundle) != 1 || byBundle[0].ID != "at-2" {
		t.Errorf("by bundle = %+v, %v", byBundle, err)
	}
	src.err = errors.New("down")
	list, err := svc.ListAgentTypes(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("list with skills-service down = %+v, %v", list, err)
	}
	for _, at := range list {
		if at.ID == "at-1" && !slices.Equal(at.Bundles, []string{"deleted", "docs"}) {
			t.Errorf("bundles with skills-service down = %v, want the stored slugs", at.Bundles)
		}
	}
	if stored, _ := repo.GetAgentType(context.Background(), "at-1"); !slices.Equal(stored.Bundles, []string{"deleted", "docs"}) {
		t.Errorf("a read changed the stored slugs: %v", stored.Bundles)
	}
}
