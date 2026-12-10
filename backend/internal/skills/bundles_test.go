package skills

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
	"sync"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/api"
	ghclient "github.com/runkora/kora/backend/internal/platform/clients/github"
	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/declarative/v1alpha1"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// memBundles is an in-memory bundle repository keyed by tenant and slug.
type memBundles struct {
	mu   sync.Mutex
	rows map[string]Bundle
	puts int
}

func newMemBundles(rows ...Bundle) *memBundles {
	m := &memBundles{rows: map[string]Bundle{}}
	for _, b := range rows {
		m.rows[b.TenantID+"/"+b.Slug] = b
	}
	return m
}

func (m *memBundles) ListBundles(_ context.Context, tenantID string) ([]Bundle, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Bundle
	for _, b := range m.rows {
		if b.TenantID == tenantID {
			out = append(out, b)
		}
	}
	slices.SortFunc(out, func(a, b Bundle) int { return strings.Compare(a.Slug, b.Slug) })
	return out, nil
}

func (m *memBundles) GetBundle(_ context.Context, tenantID, slug string) (*Bundle, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.rows[tenantID+"/"+slug]
	if !ok {
		return nil, ErrBundleNotFound
	}
	return &b, nil
}

func (m *memBundles) CreateBundle(_ context.Context, b Bundle) (*Bundle, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.rows[b.TenantID+"/"+b.Slug]; ok {
		return nil, ErrBundleExists
	}
	b.ID = "id-" + b.Slug
	m.rows[b.TenantID+"/"+b.Slug] = b
	return &b, nil
}

func (m *memBundles) UpdateBundle(_ context.Context, tenantID, slug string, apply func(*Bundle) error) (*Bundle, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.rows[tenantID+"/"+slug]
	if !ok {
		return nil, ErrBundleNotFound
	}
	if b.Source != declarative.SourceAPI {
		return nil, declarative.ErrManagedByResource
	}
	b.Skills = slices.Clone(b.Skills)
	if err := apply(&b); err != nil {
		return nil, err
	}
	m.rows[tenantID+"/"+slug] = b
	return &b, nil
}

func (m *memBundles) DeleteBundle(_ context.Context, tenantID, slug string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.rows[tenantID+"/"+slug]
	if !ok {
		return ErrBundleNotFound
	}
	if b.Source != declarative.SourceAPI {
		return declarative.ErrManagedByResource
	}
	delete(m.rows, tenantID+"/"+slug)
	return nil
}

func (m *memBundles) PutDeclaredBundle(_ context.Context, b Bundle) (*Bundle, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.puts++
	b.ID = "id-" + b.Slug
	m.rows[b.TenantID+"/"+b.Slug] = b
	return &b, nil
}

func (m *memBundles) DeleteDeclaredBundle(_ context.Context, tenantID, slug string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if b, ok := m.rows[tenantID+"/"+slug]; ok && b.Source == declarative.SourceCRD {
		delete(m.rows, tenantID+"/"+slug)
	}
	return nil
}

func (m *memBundles) ListDeclaredBundles(context.Context, string) ([]declarative.Declared, error) {
	return nil, nil
}

func (m *memBundles) BundleSlugs(ctx context.Context, tenantID string) ([]string, error) {
	rows, _ := m.ListBundles(ctx, tenantID)
	out := []string{}
	for _, b := range rows {
		out = append(out, b.Slug)
	}
	return out, nil
}

// recordingFiller records the refs each fill asks for.
type recordingFiller struct {
	mu    sync.Mutex
	fills [][]SkillRef
}

func (f *recordingFiller) fillBundled(_ context.Context, _ string, refs []SkillRef) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fills = append(f.fills, refs)
}

// bundleCatalogFor describes refs from svc and records fills.
type bundleCatalogFor struct {
	*Service
	recordingFiller
}

func (c *bundleCatalogFor) fillBundled(ctx context.Context, tenantID string, refs []SkillRef) {
	c.recordingFiller.fillBundled(ctx, tenantID, refs)
}

func inPlace(f func()) { f() }

func ref(path string) SkillRef { return SkillRef{Marketplace: "team-skills", Path: path} }

// newBundleService serves team-skills from sampleRepo for tenant example.
func newBundleService(t *testing.T, rows ...Bundle) (*BundleService, *memBundles, *bundleCatalogFor) {
	t.Helper()
	svc, _, _ := newTestService(t, sampleRepo(), testMarketplace(t, "example", "team-skills"))
	store := newMemBundles(rows...)
	catalog := &bundleCatalogFor{Service: svc}
	bs := NewBundleService(store, svc.registry, catalog, RunLimits{}, discard())
	bs.background = inPlace
	return bs, store, catalog
}

func TestBundleService_CreateValidates(t *testing.T) {
	bs, _, _ := newBundleService(t)
	cases := []struct {
		name string
		req  CreateBundleRequest
		want error
	}{
		{"bad slug", CreateBundleRequest{Slug: "Not_A_Slug", Name: "B"}, ErrInvalidBundle},
		{"no name", CreateBundleRequest{Slug: "b"}, ErrInvalidBundle},
		{"no skills", CreateBundleRequest{Slug: "b", Name: "B"}, ErrInvalidBundle},
		{"empty skills", CreateBundleRequest{Slug: "b", Name: "B", Skills: []SkillRef{}}, ErrInvalidBundle},
		{"long description", CreateBundleRequest{Slug: "b", Name: "B", Description: strings.Repeat("x", maxBundleDescription+1)}, ErrInvalidBundle},
		{"repeated skill", CreateBundleRequest{Slug: "b", Name: "B", Skills: []SkillRef{ref("skills/pdf"), ref("skills/pdf")}}, ErrInvalidBundle},
		{"dot path", CreateBundleRequest{Slug: "b", Name: "B", Skills: []SkillRef{ref("skills/../pdf")}}, ErrInvalidBundle},
		{"unknown marketplace", CreateBundleRequest{Slug: "b", Name: "B", Skills: []SkillRef{{Marketplace: "other", Path: "skills/pdf"}}}, ErrUnknownMarketplace},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := bs.CreateBundle(context.Background(), "example", tc.req); !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

// A skill the Marketplace does not serve is accepted and left out of reads.
func TestBundleService_CreateDescribesAndFills(t *testing.T) {
	bs, store, catalog := newBundleService(t)
	got, err := bs.CreateBundle(context.Background(), "example", CreateBundleRequest{
		Slug: "review", Name: "Review", Skills: []SkillRef{ref("skills/pdf"), ref("skills/gone"), ref("skills/docx")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if paths := bundlePaths(got); !slices.Equal(paths, []string{"skills/pdf", "skills/docx"}) {
		t.Errorf("skills = %v, want pdf then docx", paths)
	}
	pdf := got.Skills[0]
	if pdf.Skill == nil || pdf.Skill.Title == "" || pdf.Commit != testSHA || pdf.Repository != "example-org/skills" || got.Source != declarative.SourceAPI {
		t.Errorf("pdf = %+v, bundle %+v", pdf, got)
	}
	if row, _ := store.GetBundle(context.Background(), "example", "review"); len(row.Skills) != 3 {
		t.Errorf("stored %v, want the unserved skill kept", row.Skills)
	}
	if len(catalog.fills) != 1 || len(catalog.fills[0]) != 3 {
		t.Errorf("fills = %v, want every skill once", catalog.fills)
	}
}

func TestBundleService_UpdateFillsAddedSkills(t *testing.T) {
	bs, _, catalog := newBundleService(t, Bundle{TenantID: "example", Slug: "review", Name: "Review", Skills: []SkillRef{ref("skills/pdf")}, Source: declarative.SourceAPI})
	skills := []SkillRef{ref("skills/pdf"), ref("skills/xlsx")}
	name := "Reviews"
	got, err := bs.UpdateBundle(context.Background(), "example", "review", UpdateBundleRequest{Name: &name, Skills: &skills})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Reviews" || !slices.Equal(bundlePaths(got), []string{"skills/pdf", "skills/xlsx"}) {
		t.Errorf("bundle = %+v", got)
	}
	if len(catalog.fills) != 1 || !slices.Equal(catalog.fills[0], []SkillRef{ref("skills/xlsx")}) {
		t.Errorf("fills = %v, want only the added skill", catalog.fills)
	}
}

// A PATCH checks only the Marketplaces of the skills it adds, so a bundle that
// holds a removed Marketplace's skill can still be renamed.
func TestBundleService_UpdateChecksAddedMarketplacesOnly(t *testing.T) {
	removed := SkillRef{Marketplace: "removed", Path: "skills/a"}
	bs, store, _ := newBundleService(t, Bundle{TenantID: "example", Slug: "review", Name: "Review", Skills: []SkillRef{removed}, Source: declarative.SourceAPI})
	name := "Renamed"
	if _, err := bs.UpdateBundle(context.Background(), "example", "review", UpdateBundleRequest{Name: &name}); err != nil {
		t.Errorf("rename = %v", err)
	}
	skills := []SkillRef{removed, {Marketplace: "other", Path: "skills/b"}}
	if _, err := bs.UpdateBundle(context.Background(), "example", "review", UpdateBundleRequest{Skills: &skills}); !errors.Is(err, ErrUnknownMarketplace) {
		t.Errorf("adding another unknown marketplace = %v", err)
	}
	if row, _ := store.GetBundle(context.Background(), "example", "review"); row.Name != "Renamed" || len(row.Skills) != 1 {
		t.Errorf("row after a refused update = %+v", row)
	}
}

// failingCatalog fails every describe, as with Redis down.
type failingCatalog struct{ recordingFiller }

func (*failingCatalog) describe(context.Context, string, []SkillRef) (map[SkillRef]BundleSkill, []failedMarketplace, error) {
	return nil, nil, errors.New("redis down")
}

func (*failingCatalog) resolveRun(context.Context, string, []SkillRef, int64) (map[SkillRef]RunSkill, error) {
	return nil, errors.New("redis down")
}

// A write that commits answers with its skills even when they cannot be described.
func TestBundleService_WriteSucceedsWhenDescribeFails(t *testing.T) {
	svc, _, _ := newTestService(t, sampleRepo(), testMarketplace(t, "example", "team-skills"))
	bs := NewBundleService(newMemBundles(), svc.registry, &failingCatalog{}, RunLimits{}, discard())
	bs.background = inPlace
	got, err := bs.CreateBundle(context.Background(), "example", CreateBundleRequest{Slug: "b", Name: "B", Skills: []SkillRef{ref("skills/pdf")}})
	if err != nil || len(got.Skills) != 1 || got.Skills[0].Path != "skills/pdf" || got.Skills[0].Skill != nil || got.Skills[0].Repository != "example-org/skills" {
		t.Errorf("create = %+v, %v, want the stored skill with its repository and no catalog fields", got, err)
	}
}

func TestBundleService_DeclaredBundleRefusesWrites(t *testing.T) {
	bs, _, _ := newBundleService(t, Bundle{TenantID: "example", Slug: "gitops", Name: "G", Skills: []SkillRef{}, Source: declarative.SourceCRD})
	name := "X"
	if _, err := bs.UpdateBundle(context.Background(), "example", "gitops", UpdateBundleRequest{Name: &name}); !errors.Is(err, declarative.ErrManagedByResource) {
		t.Errorf("update err = %v", err)
	}
	if err := bs.DeleteBundle(context.Background(), "example", "gitops"); !errors.Is(err, declarative.ErrManagedByResource) {
		t.Errorf("delete err = %v", err)
	}
	if _, err := bs.UpdateBundle(context.Background(), "example", "missing", UpdateBundleRequest{Name: &name}); !errors.Is(err, ErrBundleNotFound) {
		t.Errorf("update of a missing bundle err = %v", err)
	}
}

// A Marketplace that cannot be read keeps its skills, without catalog fields,
// and is reported. A removed Marketplace's skills are left out.
func TestService_DescribeFailedAndRemovedMarketplaces(t *testing.T) {
	g := sampleRepo()
	g.refErr = ghclient.ErrUnavailable
	svc, _, _ := newTestService(t, g, testMarketplace(t, "example", "team-skills"))
	refs := []SkillRef{ref("skills/pdf"), {Marketplace: "removed", Path: "skills/pdf"}}
	got, failed, err := svc.describe(context.Background(), "example", refs)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[ref("skills/pdf")].Skill != nil || got[ref("skills/pdf")].Repository != "example-org/skills" {
		t.Errorf("described = %+v", got)
	}
	if len(failed) != 1 || failed[0].slug != "team-skills" {
		t.Errorf("failed = %+v", failed)
	}
}

// Bundled files are cached outside the browse budget when a crawl stores a
// new commit, and a browse then reads them from the cache.
func TestService_BundledFillsSkipTheBrowseBudget(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	svc, crawler, store := newTestService(t, sampleRepo(), m)
	svc.background = inPlace
	svc.bundles = fakeBundles{"example/team-skills": {"skills/pdf", "skills/missing"}}
	store.full = true

	if _, err := listOne(context.Background(), svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	want := cacheKey(m, "blob", blobSHA("forms"))
	if keys := store.bundledKeys(); !slices.Equal(keys, []string{want}) {
		t.Errorf("filled on the crawl = %v, want %v", keys, want)
	}
	fetches := crawler.fileFetches
	if file, err := svc.GetSkillFile(context.Background(), "example", "team-skills", "skills/pdf", "forms.md"); err != nil || file.Content != "forms" {
		t.Fatalf("GetSkillFile = %+v, %v", file, err)
	}
	if crawler.fileFetches != fetches {
		t.Error("a browse of a bundled file read GitHub again")
	}
}

// Bundled files past the bundle budget are served and not cached.
func TestService_BundleBudgetSpent(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	svc, _, store := newTestService(t, sampleRepo(), m)
	svc.background = inPlace
	svc.bundles = fakeBundles{"example/team-skills": {"skills/pdf"}}
	store.bundleFull = true

	if _, err := listOne(context.Background(), svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	got, err := svc.resolveRun(context.Background(), "example", []SkillRef{ref("skills/pdf")}, 0)
	if err != nil || got[ref("skills/pdf")].Files["forms.md"] != "forms" {
		t.Fatalf("resolveRun = %v, %v, want the files served", got, err)
	}
	if keys := store.bundledKeys(); len(keys) != 0 {
		t.Errorf("cached past the bundle budget: %v", keys)
	}
}

// A new commit shortens the life of the bundled files only the previous
// commit holds, and keeps the ones both hold.
func TestService_NewCommitExpiresPreviousBundledFiles(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	svc, _, store := newServiceFor(sampleRepo(), time.Minute, m)
	svc.background = inPlace
	svc.bundles = fakeBundles{"example/team-skills": {"skills/pdf"}}
	if _, err := listOne(context.Background(), svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	if len(store.expired) != 0 {
		t.Errorf("a first crawl expired %v", store.expired)
	}
	store.moveCommit(m, "old")
	store.mu.Lock()
	old := store.manifests[cacheKey(m, "skill", "old", "skills/pdf")]
	old.Files = append(slices.Clone(old.Files), manifestFile{SkillFileInfo: SkillFileInfo{Path: "gone.md"}, SHA: "gone"})
	store.manifests[cacheKey(m, "skill", "old", "skills/pdf")] = old
	store.mu.Unlock()
	store.expire(m, func(h *marketplaceHead) { h.RefETag = "" })
	if _, err := listOne(context.Background(), svc, "example", "team-skills", "", 0, 10); err != nil {
		t.Fatal(err)
	}
	if want := []string{"gone"}; !slices.Equal(store.expired, want) {
		t.Errorf("expired = %v, want %v", store.expired, want)
	}
}

func TestBundleSkillCap(t *testing.T) {
	skills := make([]SkillRef, maxBundleSkills+1)
	for i := range skills {
		skills[i] = ref(fmt.Sprintf("skills/s%d", i))
	}
	bs, _, _ := newBundleService(t)
	if _, err := bs.CreateBundle(context.Background(), "example", CreateBundleRequest{Slug: "b", Name: "B", Skills: skills}); !errors.Is(err, ErrInvalidBundle) {
		t.Errorf("API create of %d skills = %v, want ErrInvalidBundle", len(skills), err)
	}
	if _, err := bs.CreateBundle(context.Background(), "example", CreateBundleRequest{Slug: "b", Name: "B", Skills: skills[:maxBundleSkills]}); err != nil {
		t.Errorf("API create of %d skills = %v", maxBundleSkills, err)
	}
	spec := v1alpha1.SkillBundleSpec{Name: "B"}
	for _, s := range skills {
		spec.Skills = append(spec.Skills, v1alpha1.SkillBundleSkill{Marketplace: s.Marketplace, Path: s.Path})
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	a := NewBundleApplier(newMemBundles(), bs.registry, &recordingFiller{})
	res, err := a.Apply(context.Background(), declarative.Item{TenantID: "example", Name: "b", UID: "u", Spec: raw})
	if err != nil || res.Outcome != declarative.OutcomeInvalid {
		t.Errorf("declared bundle of %d skills = %+v, %v, want Invalid", len(skills), res, err)
	}
}

func TestService_FillBundled(t *testing.T) {
	m := testMarketplace(t, "example", "team-skills")
	svc, _, store := newTestService(t, sampleRepo(), m)
	svc.fillBundled(context.Background(), "example", []SkillRef{ref("skills/pdf"), ref("skills/none"), {Marketplace: "removed", Path: "x"}})
	if keys := store.bundledKeys(); !slices.Equal(keys, []string{cacheKey(m, "blob", blobSHA("forms"))}) {
		t.Errorf("filled %v", keys)
	}
	svc.fillBundled(context.Background(), "example", []SkillRef{ref("skills/pdf")})
	if keys := store.bundledKeys(); len(keys) != 1 {
		t.Errorf("a cached skill was filled again: %v", keys)
	}
}

func TestBundleApplier(t *testing.T) {
	spec := func(s string) json.RawMessage { return json.RawMessage(s) }
	item := declarative.Item{TenantID: "example", Namespace: "kora-tenant-example", Name: "review", UID: "u1", Generation: 1,
		Spec: spec(`{"name":"Review","skills":[{"marketplace":"team-skills","path":"skills/pdf"}]}`)}
	svc, _, _ := newTestService(t, sampleRepo(), testMarketplace(t, "example", "team-skills"))

	newApplier := func(rows ...Bundle) (*BundleApplier, *memBundles, *recordingFiller) {
		store, filler := newMemBundles(rows...), &recordingFiller{}
		a := NewBundleApplier(store, svc.registry, filler)
		a.background = inPlace
		return a, store, filler
	}

	a, store, filler := newApplier()
	res, err := a.Apply(context.Background(), item)
	if err != nil || res.Outcome != declarative.OutcomeProjected || !res.Ready || res.ID != "id-review" {
		t.Fatalf("apply = %+v, %v", res, err)
	}
	row, _ := store.GetBundle(context.Background(), "example", "review")
	if row.Source != declarative.SourceCRD || row.ResourceUID != "u1" || row.Name != "Review" || len(filler.fills) != 1 {
		t.Errorf("row = %+v, fills %v", row, filler.fills)
	}
	if res, _ = a.Apply(context.Background(), item); res.Outcome != declarative.OutcomeProjected || store.puts != 1 {
		t.Errorf("unchanged apply = %+v, puts %d, want no write", res, store.puts)
	}

	bad := item
	bad.Spec = spec(`{"name":"Review","skills":[{"marketplace":"team-skills","path":"../x"}]}`)
	if res, _ := a.Apply(context.Background(), bad); res.Outcome != declarative.OutcomeInvalid {
		t.Errorf("invalid spec = %+v", res)
	}
	empty := item
	empty.Spec = spec(`{"name":"Review","skills":[]}`)
	if res, _ := a.Apply(context.Background(), empty); res.Outcome != declarative.OutcomeInvalid {
		t.Errorf("no skills = %+v, want Invalid", res)
	}
	unknown := item
	unknown.Spec = spec(`{"name":"Review","skills":[{"marketplace":"later","path":"skills/pdf"}]}`)
	if res, _ := a.Apply(context.Background(), unknown); res.Outcome != declarative.OutcomePending {
		t.Errorf("unserved marketplace = %+v, want Pending", res)
	}

	a, _, _ = newApplier(Bundle{TenantID: "example", Slug: "review", Name: "API", Source: declarative.SourceAPI})
	if res, _ := a.Apply(context.Background(), item); res.Outcome != declarative.OutcomeNameConflict {
		t.Errorf("api row = %+v, want NameConflict", res)
	}
	if err := a.Delete(context.Background(), "example", "review"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.GetBundle(context.Background(), "example", "review"); err != nil {
		t.Errorf("delete removed the API bundle: %v", err)
	}
}

// bundleFixture serves the bundle and internal controllers through the real
// auth and scope chain.
type bundleFixture struct {
	t       *testing.T
	handler http.Handler
	eval    *fakeEvaluator
	signer  *testSigner
}

func newBundleFixture(t *testing.T, allow bool, rows ...Bundle) *bundleFixture {
	t.Helper()
	bs, store, _ := newBundleService(t, rows...)
	signer := newTestSigner(t)
	eval := &fakeEvaluator{allow: allow}
	server := api.NewAPI(context.Background(), discard()).Server(context.Background(), 0, "/", nil,
		NewBundleController(discard(), bs, signer.verifier, eval, noBlocklist{}),
		NewInternalController(store, bs, signer.verifier, discard()))
	return &bundleFixture{t: t, handler: server.Handler, eval: eval, signer: signer}
}

func (f *bundleFixture) do(method, target string, kora token.KoraClaims, body any, out any) int {
	f.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			f.t.Fatal(err)
		}
	}
	r := httptest.NewRequest(method, target, &buf)
	r.Header.Set("Authorization", "Bearer "+f.signer.sign(kora))
	r.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	f.handler.ServeHTTP(rr, r)
	if out != nil {
		if err := json.Unmarshal(rr.Body.Bytes(), out); err != nil {
			f.t.Fatalf("decode %s %s: %v: %s", method, target, err, rr.Body.String())
		}
	}
	return rr.Code
}

var human = token.KoraClaims{TenantID: "example", PrincipalType: token.PrincipalTypeHuman}

func TestBundleAPI_Contract(t *testing.T) {
	f := newBundleFixture(t, true, Bundle{TenantID: "example", Slug: "gitops", Name: "G", Skills: []SkillRef{}, Source: declarative.SourceCRD, Repository: "github.com/example-org/gitops"})

	var created BundleView
	if code := f.do(http.MethodPost, "/v1/bundles", human, CreateBundleRequest{Slug: "review", Name: "Review", Skills: []SkillRef{ref("skills/pdf")}}, &created); code != http.StatusCreated || created.Slug != "review" || len(created.Skills) != 1 {
		t.Errorf("POST = %d %+v", code, created)
	}
	if in := f.eval.inputs[len(f.eval.inputs)-1]; in.ResourceType != "skills" || !slices.Equal(in.PathSegments, []string{"bundles"}) || in.Action != "write" {
		t.Errorf("POST checked %+v, want skills:bundles:write", in)
	}
	var apiErr api.APIError
	if code := f.do(http.MethodPost, "/v1/bundles", human, CreateBundleRequest{Slug: "review", Name: "Again", Skills: []SkillRef{ref("skills/pdf")}}, &apiErr); code != http.StatusConflict || apiErr.Code != api.ErrCodeResourceExists {
		t.Errorf("POST of a taken slug = %d %+v", code, apiErr)
	}
	if code := f.do(http.MethodPost, "/v1/bundles", human, CreateBundleRequest{Slug: "x", Name: "X", Skills: []SkillRef{{Marketplace: "other", Path: "a"}}}, &apiErr); code != http.StatusBadRequest {
		t.Errorf("POST with an unknown marketplace = %d %+v", code, apiErr)
	}
	if code := f.do(http.MethodPost, "/v1/bundles", human, CreateBundleRequest{Slug: "x", Name: "X"}, &apiErr); code != http.StatusBadRequest || apiErr.Message != "invalid bundle: a bundle holds at least one skill" {
		t.Errorf("POST with no skills = %d %+v", code, apiErr)
	}
	if code := f.do(http.MethodPatch, "/v1/bundles/review", human, map[string]any{"skills": []SkillRef{}}, &apiErr); code != http.StatusBadRequest {
		t.Errorf("PATCH removing every skill = %d %+v", code, apiErr)
	}

	var list ListBundlesResponse
	if code := f.do(http.MethodGet, "/v1/bundles", human, nil, &list); code != http.StatusOK || len(list.Bundles) != 2 || list.Bundles[0].Slug != "gitops" || list.Bundles[0].Source != declarative.SourceCRD || list.Bundles[0].Repository == "" {
		t.Errorf("GET list = %d %+v", code, list)
	}
	if in := f.eval.inputs[len(f.eval.inputs)-1]; in.Action != "read" || len(in.PathSegments) != 0 {
		t.Errorf("GET checked %+v, want skills:read", in)
	}
	if code := f.do(http.MethodPatch, "/v1/bundles/gitops", human, map[string]string{"name": "X"}, &apiErr); code != http.StatusConflict || apiErr.Code != api.ErrCodeManagedByResource {
		t.Errorf("PATCH of a declared bundle = %d %+v", code, apiErr)
	}
	if code := f.do(http.MethodDelete, "/v1/bundles/gitops", human, nil, nil); code != http.StatusConflict {
		t.Errorf("DELETE of a declared bundle = %d", code)
	}
	if code := f.do(http.MethodDelete, "/v1/bundles/review", human, nil, nil); code != http.StatusNoContent {
		t.Errorf("DELETE = %d", code)
	}
	if code := f.do(http.MethodGet, "/v1/bundles/review", human, nil, &apiErr); code != http.StatusNotFound {
		t.Errorf("GET of a deleted bundle = %d", code)
	}
}

func TestBundleAPI_ScopeDenied(t *testing.T) {
	f := newBundleFixture(t, false)
	if code := f.do(http.MethodPost, "/v1/bundles", human, CreateBundleRequest{Slug: "review", Name: "Review"}, nil); code != http.StatusForbidden {
		t.Errorf("POST without the scope = %d, want 403", code)
	}
}

func TestInternalBundles_OnlyKoraAgents(t *testing.T) {
	f := newBundleFixture(t, true, Bundle{TenantID: "example", Slug: "b", Source: declarative.SourceAPI}, Bundle{TenantID: "example", Slug: "a", Source: declarative.SourceAPI})
	agents := token.KoraClaims{PrincipalType: token.PrincipalTypeSystem, DisplayName: AgentsComponent}
	var got BundleSlugsResponse
	if code := f.do(http.MethodGet, "/internal/v1/bundles?tenant=example", agents, nil, &got); code != http.StatusOK || !slices.Equal(got.Bundles, []string{"a", "b"}) {
		t.Errorf("kora-agents = %d %+v", code, got)
	}
	if code := f.do(http.MethodGet, "/internal/v1/bundles?tenant=other", agents, nil, &got); code != http.StatusOK || len(got.Bundles) != 0 {
		t.Errorf("another tenant = %d %+v, want an empty list", code, got)
	}
	if code := f.do(http.MethodGet, "/internal/v1/bundles", agents, nil, nil); code != http.StatusBadRequest {
		t.Errorf("no tenant = %d", code)
	}
	triggers := token.KoraClaims{PrincipalType: token.PrincipalTypeSystem, DisplayName: "kora-triggers"}
	for _, claims := range []token.KoraClaims{triggers, human} {
		if code := f.do(http.MethodGet, "/internal/v1/bundles?tenant=example", claims, nil, nil); code != http.StatusForbidden {
			t.Errorf("%s = %d, want 403", claims.DisplayName, code)
		}
	}
}

func bundlePaths(v BundleView) []string {
	var out []string
	for _, s := range v.Skills {
		out = append(out, s.Path)
	}
	return out
}

func TestBundleMembershipEdits(t *testing.T) {
	ctx := context.Background()
	pdf, hidden, doc, sheet := ref("skills/pdf"), ref("skills/absent"), ref("skills/docx"), ref("skills/xlsx")
	bs, store, _ := newBundleService(t, Bundle{TenantID: "example", Slug: "review", Name: "Review", Source: declarative.SourceAPI, Skills: []SkillRef{pdf, hidden}})
	// Two editors started from the same catalog view. A retry must be idempotent.
	for _, change := range []UpdateBundleRequest{
		{AddSkills: []SkillRef{doc}}, {AddSkills: []SkillRef{sheet}}, {AddSkills: []SkillRef{doc}, RemoveSkills: []SkillRef{pdf}},
	} {
		if _, err := bs.UpdateBundle(ctx, "example", "review", change); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.GetBundle(ctx, "example", "review")
	if err != nil || !slices.Equal(got.Skills, []SkillRef{hidden, doc, sheet}) {
		t.Fatalf("saved = %+v, %v", got, err)
	}
	for _, change := range []UpdateBundleRequest{
		{Skills: &got.Skills, AddSkills: []SkillRef{pdf}},
		{AddSkills: []SkillRef{doc}, RemoveSkills: []SkillRef{doc}},
		{RemoveSkills: got.Skills},
	} {
		if _, err := bs.UpdateBundle(ctx, "example", "review", change); !errors.Is(err, ErrInvalidBundle) {
			t.Errorf("edit %+v: %v", change, err)
		}
	}
}
