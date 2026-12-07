package triggers

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/clients/egressgateway"
	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// fakeFeedbackStore keeps delivery feedback in memory.
type fakeFeedbackStore struct {
	fmu     sync.Mutex
	origins []feedbackOrigin
	marks   []markCall
	seeds   []string
	records []feedbackWrite
}

type markCall struct {
	run, delivery string
	entry         runEntry
	turn          turnChange
}

func (s *fakeFeedbackStore) SetDeliveryFeedback(_ context.Context, tenantID, deliveryID string, f deliveryFeedback) error {
	s.fmu.Lock()
	defer s.fmu.Unlock()
	s.origins = append(s.origins, feedbackOrigin{TenantID: tenantID, DeliveryID: deliveryID, Feedback: f, DueAt: new(time.Now())})
	return nil
}

func (s *fakeFeedbackStore) MarkRunFeedback(_ context.Context, _, runID, deliveryID string, e runEntry, turn turnChange) error {
	s.fmu.Lock()
	defer s.fmu.Unlock()
	s.marks = append(s.marks, markCall{runID, deliveryID, e, turn})
	return nil
}

func (s *fakeFeedbackStore) SeedRunFeedback(_ context.Context, _, deliveryID, runID, _ string, started bool) error {
	s.fmu.Lock()
	defer s.fmu.Unlock()
	s.seeds = append(s.seeds, deliveryID+"/"+runID+"/"+map[bool]string{true: "started", false: "joined"}[started])
	return nil
}

func (s *fakeFeedbackStore) DueFeedback(_ context.Context, limit int) ([]feedbackOrigin, error) {
	s.fmu.Lock()
	defer s.fmu.Unlock()
	var due []feedbackOrigin
	for _, o := range s.origins {
		if o.DueAt != nil && len(due) < limit {
			due = append(due, o)
		}
	}
	return due, nil
}

func (s *fakeFeedbackStore) RecordFeedback(_ context.Context, w feedbackWrite) error {
	s.fmu.Lock()
	defer s.fmu.Unlock()
	s.records = append(s.records, w)
	for i := range s.origins {
		if s.origins[i].DeliveryID == w.Origin.DeliveryID {
			s.origins[i].Feedback.State, s.origins[i].DueAt = w.State, w.RetryAt
		}
	}
	return nil
}

// fakeFeedback is an integration's Feedback that records each render and
// fails with err.
type fakeFeedback struct {
	renders [][]integrations.RunView
	origins []integrations.Origin
	err     error
}

func (f *fakeFeedback) Origin(eventType string, doc any) (integrations.Origin, bool) {
	id := integrations.ResolvePath(doc, "pull_request.number")
	return integrations.Origin{Fields: map[string]string{"id": id}}, eventType == "pull_request" && id != ""
}

func (f *fakeFeedback) Render(_ context.Context, _ integrations.Writer, o integrations.Origin, runs []integrations.RunView) (integrations.State, error) {
	f.renders, f.origins = append(f.renders, runs), append(f.origins, o)
	return integrations.State{"kept": "1"}, f.err
}

func (f *fakeFeedback) Permissions(integrations.Origin) map[string]string {
	return map[string]string{"checks": "write"}
}

func (f *fakeFeedback) Author(integrations.Spec) string { return "" }

// Authored reads an event whose author field is author as one feedback wrote.
func (f *fakeFeedback) Authored(_ string, doc any, author string) bool {
	return integrations.ResolvePath(doc, "author") == author
}

type fakeRegistry struct{ entry registeredIntegration }

func (r fakeRegistry) get(tenantID, name string) (registeredIntegration, bool) {
	return r.entry, r.entry.TenantID == tenantID && r.entry.Name == name
}

type fakeConnectionMinter struct {
	err   error
	calls int
}

func (m *fakeConnectionMinter) MintNarrowedToken(context.Context, string, string, map[string]string) (egressgateway.Token, error) {
	m.calls++
	return egressgateway.Token{Token: "gh-token"}, m.err
}

type feedbackFixture struct {
	host     *Feedback
	store    *fakeFeedbackStore
	provider *fakeFeedback
	minter   *fakeConnectionMinter
}

func newFeedbackFixture(store *fakeFeedbackStore) *feedbackFixture {
	if store == nil {
		store = &fakeFeedbackStore{}
	}
	fx := &feedbackFixture{store: store, provider: &fakeFeedback{}, minter: &fakeConnectionMinter{}}
	fx.host = &Feedback{
		repo: store, minter: fx.minter, consoleURL: "https://console.example", product: "Example Agents", logger: silentLogger(),
		registry: fakeRegistry{registeredIntegration{TenantID: testTenant, Name: testIntegration, Provider: "example", Connection: testIntegration, Feedback: true, Author: "42"}},
		byProvider: func(p string) (integrations.Definition, bool) {
			return integrations.Definition{Provider: p, Feedback: fx.provider}, p == "example"
		},
	}
	return fx
}

// seed stores a due delivery with runs.
func (fx *feedbackFixture) seed(runs map[string]runEntry) {
	_ = fx.store.SetDeliveryFeedback(context.Background(), testTenant, "d-1", deliveryFeedback{Integration: testIntegration, Runs: runs})
}

// The stored views become runs oldest first, with each state's phase and the
// outcome of a failed last turn on a waiting or completed run.
func TestFeedbackViews(t *testing.T) {
	fx := newFeedbackFixture(nil)
	cases := []struct {
		state, turn string
		phase       integrations.Phase
		outcome     integrations.Outcome
	}{
		{"pending", "", integrations.PhaseQueued, ""},
		{"starting", "", integrations.PhaseQueued, ""},
		{"active", "failure", integrations.PhaseWorking, integrations.OutcomeSuccess},
		{"completing", "", integrations.PhaseWorking, integrations.OutcomeSuccess},
		{"idle", "", integrations.PhaseWaiting, integrations.OutcomeSuccess},
		{"idle", "failure", integrations.PhaseWaiting, integrations.OutcomeFailure},
		{"idle", "action_required", integrations.PhaseWaiting, integrations.OutcomeActionRequired},
		{"completed", "", integrations.PhaseEnded, integrations.OutcomeSuccess},
		{"completed", "failure", integrations.PhaseEnded, integrations.OutcomeFailure},
		{"failed", "", integrations.PhaseEnded, integrations.OutcomeFailure},
		{"budget_exhausted", "", integrations.PhaseEnded, integrations.OutcomeActionRequired},
		{"terminated", "failure", integrations.PhaseEnded, integrations.OutcomeCancelled},
	}
	for _, tc := range cases {
		got := fx.host.views(map[string]runEntry{"run-1": {Agent: "pr reviewer", State: tc.state, Outcome: tc.turn, Started: true}})
		if len(got) != 1 || got[0].Phase != tc.phase || got[0].Outcome != tc.outcome || !got[0].Started ||
			got[0].URL != "https://console.example/agents/pr%20reviewer/runs/run-1" {
			t.Errorf("%s with turn %q = %+v, want %s/%s", tc.state, tc.turn, got, tc.phase, tc.outcome)
		}
	}
	got := fx.host.views(map[string]runEntry{
		"run-b": {Agent: "a", State: "active", StartedAt: "2026-12-07T09:00:02Z"},
		"run-a": {Agent: "a", State: "active", StartedAt: "2026-12-07T09:00:01Z"},
		"run-c": {State: "pending"},
	})
	if len(got) != 2 || got[0].RunID != "run-a" || got[1].RunID != "run-b" {
		t.Errorf("views = %+v, want run-a then run-b, and no run without an agent", got)
	}
}

// A render writes the runs and keeps the state Render returns. A run change
// marks the delivery due again, and the next sweep renders it again.
func TestFeedbackSweep_Writes(t *testing.T) {
	fx := newFeedbackFixture(nil)
	fx.seed(map[string]runEntry{"run-1": {Agent: "reviewer", State: "active", Started: true}})
	fx.host.sweepOnce(context.Background())
	rec := fx.store.records[0]
	if len(fx.provider.renders) != 1 || fx.provider.origins[0].ID != "d-1" || rec.Reason != "" || rec.RetryAt != nil || rec.State["kept"] != "1" {
		t.Fatalf("record = %+v, renders %+v, want one written render", rec, fx.provider.renders)
	}
	fx.host.sweepOnce(context.Background())
	if len(fx.provider.renders) != 1 {
		t.Errorf("a settled delivery rendered again")
	}
}

// A failure that can pass is tried again in one minute. A refusal waits for
// the next change of a run. Each records a failed write event.
func TestFeedbackSweep_RetriesAndStops(t *testing.T) {
	cases := []struct {
		name         string
		mintErr, err error
		reason       string
		retry        bool
	}{
		{"provider unavailable", nil, integrations.ErrFeedbackUnavailable, "unavailable", true},
		{"deadline", nil, context.DeadlineExceeded, "unavailable", true},
		{"refused", nil, integrations.ErrFeedbackRefused, "refused", false},
		{"unclassified", nil, errors.New("boom"), "refused", false},
		{"mint unavailable", egressgateway.ErrUnavailable, nil, "mint_failed", true},
		{"mint refused", egressgateway.ErrUnexpectedStatus, nil, "mint_failed", false},
		{"lock lost", nil, fmt.Errorf("%w: %w", integrations.ErrFeedbackRefused, context.Canceled), "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newFeedbackFixture(nil)
			fx.seed(map[string]runEntry{"run-1": {Agent: "reviewer", State: "idle"}})
			fx.minter.err, fx.provider.err = tc.mintErr, tc.err
			fx.host.sweepOnce(context.Background())
			rec := fx.store.records[0]
			if rec.Reason != tc.reason || rec.Provider != "example" {
				t.Errorf("record = %+v, want reason %s", rec, tc.reason)
			}
			wait := time.Minute
			if tc.reason == "" {
				wait = 0
			}
			if tc.retry != (rec.RetryAt != nil) || (tc.retry && time.Until(*rec.RetryAt).Round(time.Second) != wait) {
				t.Errorf("retry at %v, want retry %v in one minute", rec.RetryAt, tc.retry)
			}
		})
	}
}

// An integration with feedback off or with no connection, such as a Slack
// integration without a bot token, or a delivery with no run named yet,
// writes nothing and settles.
func TestFeedbackSweep_NothingToWrite(t *testing.T) {
	fx := newFeedbackFixture(nil)
	fx.seed(map[string]runEntry{"run-1": {State: "pending"}})
	fx.host.sweepOnce(context.Background())
	off := newFeedbackFixture(nil)
	off.seed(map[string]runEntry{"run-1": {Agent: "reviewer", State: "active"}})
	off.host.registry = fakeRegistry{registeredIntegration{TenantID: testTenant, Name: testIntegration, Provider: "example", Connection: testIntegration}}
	off.host.sweepOnce(context.Background())
	noConnection := newFeedbackFixture(nil)
	noConnection.seed(map[string]runEntry{"run-1": {Agent: "reviewer", State: "active"}})
	noConnection.host.registry = fakeRegistry{registeredIntegration{TenantID: testTenant, Name: testIntegration, Provider: "example", Feedback: true}}
	noConnection.host.sweepOnce(context.Background())
	for _, f := range []*feedbackFixture{fx, off, noConnection} {
		if len(f.provider.renders) != 0 || f.minter.calls != 0 || f.store.origins[0].DueAt != nil || f.store.records[0].Reason != "" {
			t.Errorf("renders %d mints %d record %+v, want none and the delivery settled", len(f.provider.renders), f.minter.calls, f.store.records[0])
		}
	}
}

// Each run event writes the run's view and its effect on the last turn; other events write nothing.
func TestFeedbackHandleRunEvent(t *testing.T) {
	envelope := []byte(`{"data":{"entity":{"id":"run-1","agent":"reviewer","state":"idle","delivery_id":"d-1","started_at":"2026-12-07T09:00:00+10:00"}}}`)
	head := func(typ events.Type) eventHead { return eventHead{Type: string(typ), Tenant: testTenant} }
	entry := runEntry{Agent: "reviewer", State: "idle", StartedAt: "2026-12-06T23:00:00Z"}
	cases := []struct {
		typ  events.Type
		turn *turnChange
	}{
		{events.RunCreated, &turnChange{}},
		{events.RunStarted, &turnChange{Clear: true}},
		{events.RunResumed, &turnChange{Clear: true}},
		{events.RunErrored, &turnChange{Set: integrations.OutcomeFailure}},
		{events.RunGuardrailPaused, &turnChange{Set: integrations.OutcomeActionRequired}},
		{events.RunIdle, &turnChange{}},
		{events.RunCompleted, &turnChange{}},
		{events.RunTerminated, &turnChange{}},
		{events.RunSummarized, nil},
		{events.SourceCreated, nil},
	}
	for _, tc := range cases {
		fx := newFeedbackFixture(nil)
		if err := fx.host.HandleRunEvent(context.Background(), head(tc.typ), envelope); err != nil {
			t.Fatalf("%s: %v", tc.typ, err)
		}
		var want []markCall
		if tc.turn != nil {
			want = []markCall{{"run-1", "d-1", entry, *tc.turn}}
		}
		if !slices.Equal(fx.store.marks, want) {
			t.Errorf("%s marks = %+v, want %+v", tc.typ, fx.store.marks, want)
		}
	}
	var none *Feedback
	if err := none.HandleRunEvent(context.Background(), head(events.RunCreated), envelope); err != nil {
		t.Errorf("no feedback: %v", err)
	}
}

// An integration delivery that queues a fire stores its origin, and the run
// it starts is seeded on it as started.
func TestFeedback_Ingest(t *testing.T) {
	svc, deps, src := senderSetup(t, testIntegration, &fakeSenderLinks{})
	fx := newFeedbackFixture(&deps.repo.fakeFeedbackStore)
	svc.SetFeedback(fx.host, nil)

	d := ingestFrom(t, svc, deps, src, senderBody(583231, "Dana-Lee"))
	store := &deps.repo.fakeFeedbackStore
	if len(store.origins) != 1 || store.origins[0].DeliveryID != d.ID || store.origins[0].Feedback.Fields["id"] != "42" ||
		store.origins[0].Feedback.Integration != testIntegration {
		t.Fatalf("origins = %+v, want the delivery's", store.origins)
	}
	if !slices.Equal(store.seeds, []string{d.ID + "/run-1/started"}) {
		t.Errorf("seeds = %v, want the started run", store.seeds)
	}
}

// A delivery about an item the integration's feedback wrote starts nothing
// and stores no origin. One by another author fires as any delivery does.
func TestFeedback_IngestAuthored(t *testing.T) {
	svc, deps, src := senderSetup(t, testIntegration, &fakeSenderLinks{})
	svc.SetFeedback(newFeedbackFixture(&deps.repo.fakeFeedbackStore).host, nil)
	for i, author := range []string{"42", "7"} {
		body := []byte(`{"action":"opened","pull_request":{"number":43},"author":"` + author + `"}`)
		headers := sign(src.Secret, body)
		headers.Set("X-Github-Delivery", "delivery-"+author)
		if _, err := svc.Ingest(context.Background(), src.ID, headers, body); err != nil {
			t.Fatalf("Ingest: %v", err)
		}
		drainPending(t, svc, deps.repo)
		if got := deps.agents.callCount(); got != i {
			t.Errorf("author %s: runs started = %d, want %d", author, got, i)
		}
		if got := len(deps.repo.fakeFeedbackStore.origins); got != i {
			t.Errorf("author %s: origins = %d, want %d", author, got, i)
		}
	}
}
