package agents

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

// fakeLinkChainReader keeps the chain's runs in scope with readsRun, the Go twin of the list's SQL.
type fakeLinkChainReader struct {
	runs  []Run
	label string
	read  bool
	scope RunScope
}

func (f *fakeLinkChainReader) linkChainRuns(_ context.Context, tenantID, chainID string, scope RunScope, limit int) ([]Run, string, error) {
	f.read, f.scope = true, scope
	var out []Run
	for _, r := range f.runs {
		if r.LinkChainID == chainID && readsRun(tenantID, scope, &r) && len(out) < limit {
			out = append(out, r)
		}
	}
	return out, f.label, nil
}

func ids(runs []Run) []string {
	out := make([]string, len(runs))
	for i, r := range runs {
		out[i] = r.ID
	}
	return out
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
	if !slices.Equal(ids(got.Runs), []string{"run-0", "run-2"}) {
		t.Errorf("runs = %v, want run-0 and run-2", ids(got.Runs))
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
	seedRun(t, repo, Run{ID: "late", TenantID: "t1", AgentTypeID: "at-auto", State: RunStateCompleted, LinkChainID: "c1"})
	reader := &fakeLinkChainReader{}
	for range maxLinkChainRuns {
		reader.runs = append(reader.runs, Run{ID: "early", TenantID: "t1", AgentTypeID: "at-auto", LinkChainID: "c1"})
	}
	reader.runs = append(reader.runs, Run{ID: "late", TenantID: "t1", AgentTypeID: "at-auto", LinkChainID: "c1"})
	svc.run.SetLinkChainReader(reader)
	ctx := patCtx("t1")

	got, err := svc.run.LinkChain(ctx, "alone")
	if err != nil || !slices.Equal(ids(got.Runs), []string{"alone"}) || got.LinkedBy != nil || reader.read {
		t.Errorf("LinkChain(alone) = %v, %v, read %v; want only the run", ids(got.Runs), err, reader.read)
	}
	got, err = svc.run.LinkChain(ctx, "late")
	if err != nil || len(got.Runs) != maxLinkChainRuns+1 || got.Runs[maxLinkChainRuns].ID != "late" {
		t.Errorf("LinkChain(late) = %d runs, %v; want the cap and the open run last", len(got.Runs), err)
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
