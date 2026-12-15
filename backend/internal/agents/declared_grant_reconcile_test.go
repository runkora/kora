package agents

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	policyclient "github.com/runkora/kora/backend/internal/platform/clients/policy"
	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// grantWriter is an agent writer whose grant reconcile consults a vocabulary and counts its calls.
// A reconcile restores the declared scope only while the vocabulary holds it, and writes nothing
// when the stored grant already matches.
type grantWriter struct {
	agentWriter
	scope      string
	vocabulary map[string]bool
	stored     map[string]bool
	reconciles int
	creates    int
	err        error
}

func (w *grantWriter) ReconcileGrant(_ context.Context, _ AgentType) error {
	w.reconciles++
	if w.err != nil {
		return w.err
	}
	if w.stored[w.scope] {
		return nil
	}
	if !w.vocabulary[w.scope] {
		return &policyclient.ScopeNotInVocabularyError{Scope: w.scope}
	}
	w.stored[w.scope] = true
	w.creates++
	return nil
}

const reconcileScope = "mcp:github:create_review:use"

func newGrantApplier(t *testing.T) (*AgentApplier, *mockRepository, *grantWriter, declarative.Item) {
	t.Helper()
	ctx := context.Background()
	a, repo, _ := newAgentApplier()
	it := item(t, "code-reviewer", "uid-1", 1, agentSpec(), agentRefs)
	res, err := a.Apply(ctx, it)
	if err != nil {
		t.Fatal(err)
	}
	waitActive(t, repo, res.ID)
	w := &grantWriter{agentWriter: a.writer, scope: reconcileScope, vocabulary: map[string]bool{}, stored: map[string]bool{}}
	a.writer = w
	return a, repo, w, it
}

func TestAgentApplierRestoresGrantWhenScopeReturns(t *testing.T) {
	a, _, w, it := newGrantApplier(t)
	ctx := context.Background()

	// The scope is not in the vocabulary: the agent is pending and names it.
	res, err := a.Apply(ctx, it)
	if err != nil || res.Outcome != declarative.OutcomePending || !strings.Contains(res.Message, reconcileScope) {
		t.Fatalf("scope missing = %+v, %v; want Pending naming %s", res, err, reconcileScope)
	}
	if w.stored[reconcileScope] {
		t.Fatal("grant written for a scope outside the vocabulary")
	}

	// The scope returns, with no Agent change: the same generation restores the grant.
	w.vocabulary[reconcileScope] = true
	res, err = a.Apply(ctx, it)
	if err != nil || res.Outcome != declarative.OutcomeProjected || !res.Ready {
		t.Fatalf("scope back = %+v, %v; want Projected and Ready", res, err)
	}
	if !w.stored[reconcileScope] || w.creates != 1 {
		t.Errorf("grant stored=%v creates=%d, want the scope restored once", w.stored[reconcileScope], w.creates)
	}

	// The grant matches now: another apply writes nothing.
	if _, err = a.Apply(ctx, it); err != nil || w.creates != 1 {
		t.Errorf("matching grant: err=%v creates=%d, want no further write", err, w.creates)
	}
}

// A catalog that loses a tool and regains it leaves the grant holding the scope again.
func TestAgentApplierGrantSurvivesCatalogFlap(t *testing.T) {
	a, _, w, it := newGrantApplier(t)
	ctx := context.Background()
	w.vocabulary[reconcileScope] = true
	if _, err := a.Apply(ctx, it); err != nil || !w.stored[reconcileScope] {
		t.Fatalf("initial apply: %v stored=%v", err, w.stored[reconcileScope])
	}
	// The prune strips the scope from the grant and the vocabulary.
	delete(w.vocabulary, reconcileScope)
	delete(w.stored, reconcileScope)
	if res, _ := a.Apply(ctx, it); res.Outcome != declarative.OutcomePending {
		t.Fatalf("while the tool is gone: %+v, want Pending", res)
	}
	w.vocabulary[reconcileScope] = true
	if res, err := a.Apply(ctx, it); err != nil || !res.Ready || !w.stored[reconcileScope] {
		t.Fatalf("tool back: %+v, %v stored=%v, want the grant restored", res, err, w.stored[reconcileScope])
	}
}

// Another refusal is returned so the operator retries.
func TestAgentApplierGrantReconcileError(t *testing.T) {
	a, _, w, it := newGrantApplier(t)
	w.err = errors.New("policy service unavailable")
	if _, err := a.Apply(context.Background(), it); err == nil {
		t.Error("reconcile failure returned no error")
	}
}

// Only an active row has a grant to reconcile.
func TestAgentApplierSkipsGrantForInactiveRow(t *testing.T) {
	a, repo, w, it := newGrantApplier(t)
	at, err := repo.GetAgentTypeBySlug(context.Background(), applierTenant, "code-reviewer")
	if err != nil {
		t.Fatal(err)
	}
	at.State = AgentTypeStateProvisioning
	if err := repo.UpdateAgentType(context.Background(), *at); err != nil {
		t.Fatal(err)
	}
	res, err := a.Apply(context.Background(), it)
	if err != nil || res.Ready || w.reconciles != 0 {
		t.Errorf("inactive row: %+v, %v reconciles=%d, want none", res, err, w.reconciles)
	}
}

func TestReconcileGrantReportsPolicyRefusal(t *testing.T) {
	repo := newMockRepository()
	k8s := &mockK8s{ensureAgentGrantErr: &policyclient.ScopeNotInVocabularyError{Scope: reconcileScope}}
	svc := NewAgentTypeService(repo, repo, k8s, NewAuthz(&scopedEvaluator{}), nil, lockedTenants{}, AgentTypeServiceConfig{
		MaxConcurrentRuns: 5,
		TenantNamespaceFn: func(id string) string { return "kora-tenant-" + id },
	}, logging.NewLoggerWithOutput(io.Discard))
	err := svc.ReconcileGrant(context.Background(), AgentType{ID: "a1", TenantID: "acme", Slug: "reviewer"})
	if !errors.Is(err, policyclient.ErrScopeNotInVocabulary) || !strings.Contains(err.Error(), reconcileScope) {
		t.Errorf("ReconcileGrant = %v, want the refusal naming the scope", err)
	}
	if err := (&AgentTypeService{k8s: &mockK8s{}, cfg: AgentTypeServiceConfig{TenantNamespaceFn: func(string) string { return "ns" }}}).ReconcileGrant(context.Background(), AgentType{}); err != nil {
		t.Errorf("ReconcileGrant = %v, want nil", err)
	}
}
