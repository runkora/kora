package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

// fakeLinkChainReader keeps the chain's runs in scope with readsRun, the Go twin of the list's SQL.
type fakeLinkChainReader struct {
	runs  []Run
	label string
	read  bool
	scope RunScope
	err   error
}

func (f *fakeLinkChainReader) linkChainRuns(_ context.Context, tenantID, chainID string, scope RunScope, limit int) ([]Run, string, error) {
	f.read, f.scope = true, scope
	if f.err != nil {
		return nil, "", f.err
	}
	var out []Run
	for _, r := range f.runs {
		if r.LinkChainID == chainID && readsRun(tenantID, scope, &r) && len(out) < limit {
			out = append(out, r)
		}
	}
	return out, f.label, nil
}

// The chain read lists only the runs the caller may read under the run list's scope, and a
// caller who cannot read the open run gets not found without a chain read.
func TestLinkChain_Visibility(t *testing.T) {
	svc, repo, _, _ := newTestServiceWithEval(t, coversEvaluator{granted: []string{"agents:runs:helper:read"}})
	seedAgentType(t, repo, AgentType{ID: "at-auto", TenantID: "t1", Slug: "helper"})
	seedAgentType(t, repo, AgentType{ID: "at-other", TenantID: "t1", Slug: "other"})
	chain := []Run{
		{ID: "run-0", TenantID: "t1", AgentTypeID: "at-auto", LinkChainID: "c1", CreatedBy: "carol"},
		{ID: "run-1", TenantID: "t1", AgentTypeID: "at-other", LinkChainID: "c1", CreatedBy: "carol"},
		{ID: "run-2", TenantID: "t1", AgentTypeID: "at-auto", LinkChainID: "c1", CreatedBy: "carol"},
	}
	for _, r := range chain {
		r.State = RunStateCompleted
		seedRun(t, repo, r)
	}
	reader := &fakeLinkChainReader{runs: chain, label: "CON-355"}
	svc.run.SetLinkChainReader(reader)
	ctx := patCtx("t1")

	got, err := svc.run.LinkChain(ctx, "run-2")
	if err != nil {
		t.Fatalf("LinkChain: %v", err)
	}
	if !slices.Equal(runIDs(got.Runs), []string{"run-0", "run-2"}) {
		t.Errorf("runs = %v, want run-0 and run-2", runIDs(got.Runs))
	}
	if !slices.Equal(reader.scope.AgentTypeIDs, []string{"at-auto"}) || reader.scope.Vis.Subject != "bob" {
		t.Errorf("scope = %+v, want the run list's scope", reader.scope)
	}
	if got.LinkedBy == nil || *got.LinkedBy != "CON-355" {
		t.Errorf("linked_by = %v, want CON-355", got.LinkedBy)
	}

	reader.read = false
	if _, err := svc.run.LinkChain(ctx, "run-1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("LinkChain of an unreadable run = %v, want ErrNotFound", err)
	}
	if reader.read {
		t.Error("a denied read reached storage")
	}
}

// A run in no chain returns itself, and the open run stays in the chain when the cap leaves it out.
func TestLinkChain_OpenRun(t *testing.T) {
	svc, repo, _, _ := newTestServiceWithEval(t, coversEvaluator{granted: []string{"agents:runs:read"}})
	seedRun(t, repo, Run{ID: "alone", TenantID: "t1", AgentTypeID: "at-auto", State: RunStateCompleted})
	reader := &fakeLinkChainReader{}
	start := time.Now()
	seedRun(t, repo, Run{ID: "late", TenantID: "t1", AgentTypeID: "at-auto", State: RunStateCompleted, LinkChainID: "c1", CreatedAt: start.Add(time.Hour)})
	for i := range maxLinkChainRuns {
		reader.runs = append(reader.runs, Run{ID: fmt.Sprintf("early-%03d", i), TenantID: "t1", AgentTypeID: "at-auto", LinkChainID: "c1", CreatedAt: start.Add(time.Duration(i) * time.Second)})
	}
	reader.runs = append(reader.runs, Run{ID: "late", TenantID: "t1", AgentTypeID: "at-auto", LinkChainID: "c1", CreatedAt: start.Add(time.Hour)})
	svc.run.SetLinkChainReader(reader)
	ctx := patCtx("t1")

	got, err := svc.run.LinkChain(ctx, "alone")
	if err != nil || !slices.Equal(runIDs(got.Runs), []string{"alone"}) || got.LinkedBy != nil || reader.read {
		t.Errorf("LinkChain(alone) = %v, %v, read %v; want only the run", runIDs(got.Runs), err, reader.read)
	}
	got, err = svc.run.LinkChain(ctx, "late")
	if err != nil || len(got.Runs) != maxLinkChainRuns+1 || got.Runs[maxLinkChainRuns].ID != "late" {
		t.Errorf("LinkChain(late) = %d runs, %v; want the cap and the open run last", len(got.Runs), err)
	}
}

// An open run the chain read leaves out lands in start order, and every run carries its usage.
func TestLinkChain_OpenRunInOrder(t *testing.T) {
	svc, repo, _, _ := newTestServiceWithEval(t, coversEvaluator{granted: []string{"agents:runs:read"}})
	start := time.Now()
	run := func(id string, minutes int) Run {
		return Run{ID: id, TenantID: "t1", AgentTypeID: "at-auto", State: RunStateCompleted, LinkChainID: "c1",
			CreatedAt: start.Add(time.Duration(minutes) * time.Minute)}
	}
	seedRun(t, repo, run("middle", 5))
	repo.usage = map[string]RunUsage{"first": {CostUSD: 0.5}, "middle": {CostUSD: 0.25}}
	// The fake returns the first and last runs only, as a read that leaves the open run out does.
	svc.run.SetLinkChainReader(&fakeLinkChainReader{runs: []Run{run("first", 0), run("last", 10)}})

	got, err := svc.run.LinkChain(patCtx("t1"), "middle")
	if err != nil || !slices.Equal(runIDs(got.Runs), []string{"first", "middle", "last"}) {
		t.Fatalf("LinkChain = %v, %v; want first, middle, last", runIDs(got.Runs), err)
	}
	if got.Runs[0].Usage.CostUSD != 0.5 || got.Runs[1].Usage.CostUSD != 0.25 || got.Runs[2].Usage.CostUSD != 0 {
		t.Errorf("usage = %v, %v, %v; want each run's own", got.Runs[0].Usage, got.Runs[1].Usage, got.Runs[2].Usage)
	}
}

// A service built without a chain reader reads every chain as not found instead of panicking.
func TestLinkChain_NoReader(t *testing.T) {
	svc, repo, _, _ := newTestServiceWithEval(t, coversEvaluator{granted: []string{"agents:runs:read"}})
	seedRun(t, repo, Run{ID: "run-1", TenantID: "t1", AgentTypeID: "at-auto", State: RunStateCompleted})
	if _, err := svc.run.LinkChain(patCtx("t1"), "run-1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("LinkChain = %v, want ErrNotFound", err)
	}
}

func TestChainLabel(t *testing.T) {
	linkable := &RunObject{Key: "plane:x/1", Linkable: true}
	for _, tc := range []struct {
		name    string
		sources []RunSource
		want    string
	}{
		{"none", nil, ""},
		{"first direct linkable", []RunSource{
			{Label: "repo", Object: &RunObject{Key: "github:x"}},
			{Label: "KORA-1", Origin: RunSourceInherited, Object: linkable},
			{Label: "CON-355", Object: linkable},
			{Label: "PR #2", Origin: RunSourceDirect, Object: linkable},
		}, "CON-355"},
		{"inferred only", []RunSource{{Label: "KORA-1", Origin: RunSourceInferred, Object: linkable}}, ""},
		{"no object", []RunSource{{Label: "link"}}, ""},
	} {
		if got := chainLabel(tc.sources); got != tc.want {
			t.Errorf("%s: chainLabel = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestHandleLinkChain(t *testing.T) {
	c, repo, _, _ := newTestController(t)
	seedRun(t, repo, Run{ID: "run-1", TenantID: defaultTestTenant, AgentTypeID: "at-1", State: RunStateCompleted})
	c.runs.SetLinkChainReader(&fakeLinkChainReader{})
	get := func(id string) *httptest.ResponseRecorder {
		req := withTenantRequest(httptest.NewRequest(http.MethodGet, "/", nil), defaultTestTenant)
		req.SetPathValue("id", id)
		w := httptest.NewRecorder()
		c.handleLinkChain(w, req)
		return w
	}
	if w := get("missing"); w.Code != http.StatusNotFound {
		t.Errorf("unknown run: status %d, want 404", w.Code)
	}
	w := get("run-1")
	var body struct {
		Runs     []Run           `json:"runs"`
		LinkedBy json.RawMessage `json:"linked_by"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); w.Code != http.StatusOK || err != nil {
		t.Fatalf("status %d, %v: %s", w.Code, err, w.Body.String())
	}
	if len(body.Runs) != 1 || body.Runs[0].ID != "run-1" || string(body.LinkedBy) != "null" {
		t.Errorf("body = %s, want the run and a null linked_by", w.Body.String())
	}
}

// A failed chain read is a 500.
func TestHandleLinkChain_ReadFails(t *testing.T) {
	c, repo, _, _ := newTestController(t)
	seedRun(t, repo, Run{ID: "run-1", TenantID: defaultTestTenant, AgentTypeID: "at-1", State: RunStateCompleted, LinkChainID: "c1"})
	c.runs.SetLinkChainReader(&fakeLinkChainReader{err: errors.New("database down")})
	req := withTenantRequest(httptest.NewRequest(http.MethodGet, "/", nil), defaultTestTenant)
	req.SetPathValue("id", "run-1")
	w := httptest.NewRecorder()
	c.handleLinkChain(w, req)
	if w.Code != http.StatusInternalServerError {
		t.Errorf("status %d, want 500: %s", w.Code, w.Body.String())
	}
}
