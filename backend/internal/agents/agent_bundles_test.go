package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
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
	// skills:bundle:use covers every bundle scope the agents compile.
	svc.SetCallerScopes(append(slices.Clone(broadScopes), heldScopes{"skills:bundle:use"}...))
	svc.SetBundleSource(src)
	svc.SetBundleAgents(repo)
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
	// A caller who may not use a bundle cannot give it to an agent.
	src.err = nil
	svc.SetCallerScopes(broadScopes)
	if _, err := svc.CreateAgentType(ctx, CreateAgentTypeRequest{Name: "Bot", Slug: "bot-5", Bundles: []string{"docs"}}); !errors.Is(err, ErrScopeCeiling) {
		t.Errorf("caller without the bundle scope = %v, want ErrScopeCeiling", err)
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
	if gone, err := svc.ListAgentTypesByBundle(ctx, "deleted"); err != nil || len(gone) != 0 {
		t.Errorf("a deleted bundle lists %+v, %v, want no agents", gone, err)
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

// The handlers answer an unknown bundle with 400, unreachable bundles with 503,
// ids alongside bundle with 400, and list a bundle's agents.
func TestHandleAgentTypes_Bundles(t *testing.T) {
	c, repo, _, _ := newTestController(t)
	src := &fakeBundleSource{slugs: []string{"review"}}
	c.agentTypes.SetBundleSource(src)
	c.agentTypes.SetBundleAgents(repo)
	c.agentTypes.SetCallerScopes(append(slices.Clone(broadScopes), heldScopes{"skills:bundle:use"}...))
	create := func(slug string, bundles ...string) int {
		return postJSON(t, c.handleCreateAgentType, map[string]any{
			"name": "Bot", "slug": slug, "model_id": "anthropic/claude-sonnet-5", "bundles": bundles,
		}).Code
	}
	if code := create("bot-a", "review"); code != http.StatusCreated {
		t.Errorf("a known bundle = %d, want 201", code)
	}
	if code := create("bot-b", "gone"); code != http.StatusBadRequest {
		t.Errorf("an unknown bundle = %d, want 400", code)
	}
	src.err = errors.New("down")
	if code := create("bot-c", "review"); code != http.StatusServiceUnavailable {
		t.Errorf("bundles unavailable = %d, want 503", code)
	}
	src.err = nil
	if w := getRequest(t, c.handleListAgentTypes, "bundle=review&ids=x"); w.Code != http.StatusBadRequest {
		t.Errorf("ids with bundle = %d, want 400", w.Code)
	}
	w := getRequest(t, c.handleListAgentTypes, "bundle=review")
	var body struct {
		AgentTypes []AgentType `json:"agent_types"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != http.StatusOK || len(body.AgentTypes) != 1 || body.AgentTypes[0].Slug != "bot-a" {
		t.Errorf("bundle filter = %d %s", w.Code, w.Body.String())
	}
}

// An API write holds an agent to 50 bundles, the Agent resource's limit.
func TestAgentTypeBundles_Cap(t *testing.T) {
	slugs := make([]string, maxAgentBundles+1)
	for i := range slugs {
		slugs[i] = fmt.Sprintf("b%02d", i)
	}
	svc, _ := newBundleTestService(t, &fakeBundleSource{slugs: slugs})
	ctx := withTenantCtx(context.Background(), "t-1")
	if _, err := svc.CreateAgentType(ctx, CreateAgentTypeRequest{Name: "Bot", Slug: "bot", Bundles: slugs}); !errors.Is(err, ErrTooManyBundles) {
		t.Errorf("%d bundles = %v, want ErrTooManyBundles", len(slugs), err)
	}
	if _, err := svc.CreateAgentType(ctx, CreateAgentTypeRequest{Name: "Bot", Slug: "bot", Bundles: slugs[:maxAgentBundles]}); err != nil {
		t.Errorf("%d bundles = %v", maxAgentBundles, err)
	}
}

// An update past the cap is refused, and the handler answers it with 400.
func TestUpdateAgentType_BundleCap(t *testing.T) {
	c, repo, _, _ := newTestController(t)
	slugs := make([]string, maxAgentBundles+1)
	for i := range slugs {
		slugs[i] = fmt.Sprintf("b%02d", i)
	}
	c.agentTypes.SetBundleSource(&fakeBundleSource{slugs: slugs})
	seedAgentType(t, repo, AgentType{ID: "at-1", TenantID: defaultTestTenant, Slug: "bot"})
	raw, err := json.Marshal(map[string]any{"bundles": slugs})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	req := withTenantRequest(httptest.NewRequest(http.MethodPatch, "/api/v1/agent-types/at-1", bytes.NewReader(raw)), defaultTestTenant)
	req.SetPathValue("id", "at-1")
	w := httptest.NewRecorder()
	c.handleUpdateAgentType(w, req)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), ErrTooManyBundles.Error()) {
		t.Errorf("%d bundles = %d %s, want 400", len(slugs), w.Code, w.Body.String())
	}
	if stored, _ := repo.GetAgentType(context.Background(), "at-1"); len(stored.Bundles) != 0 {
		t.Errorf("a refused update stored %d bundles", len(stored.Bundles))
	}
}

// The bundle filter fails when kora-agents never wired its store.
func TestListAgentTypesByBundle_Unwired(t *testing.T) {
	svc, _ := newModeTestService(t, "agents:types:read")
	if _, err := svc.ListAgentTypesByBundle(withTenantCtx(context.Background(), "t-1"), "review"); !errors.Is(err, errBundleFilterUnwired) {
		t.Errorf("unwired filter = %v, want errBundleFilterUnwired", err)
	}
}
