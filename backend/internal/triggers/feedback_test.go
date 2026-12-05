package triggers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/clients/egressgateway"
	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// writeRegistry writes an integrations.json with one GitHub integration and returns its registry.
func writeRegistry(t *testing.T, feedback bool, apiURL string) *IntegrationRegistry {
	t.Helper()
	return writeTenantRegistry(t, testTenant, feedback, apiURL)
}

// writeTenantRegistry is writeRegistry for the tenant.
func writeTenantRegistry(t *testing.T, tenant string, feedback bool, apiURL string) *IntegrationRegistry {
	t.Helper()
	return writeEntry(t, registeredIntegration{TenantID: tenant, Provider: "github", Connection: testIntegration, Feedback: feedback, APIURL: apiURL})
}

// writeEntry writes an integrations.json with the one integration e, of the test tenant when e names none.
func writeEntry(t *testing.T, e registeredIntegration) *IntegrationRegistry {
	t.Helper()
	path := filepath.Join(t.TempDir(), "integrations.json")
	if e.TenantID == "" {
		e.TenantID = testTenant
	}
	e.Namespace, e.Name = "kora-tenant-example", testIntegration
	data, _ := json.Marshal([]registeredIntegration{e})
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return NewIntegrationRegistry(path, silentLogger())
}

// originBody is a pull_request event on a repository, with a head sha.
var originBody = []byte(`{"action":"opened","repository":{"id":42,"full_name":"example-org/api"},
	"pull_request":{"number":7,"head":{"sha":"abc123"},"html_url":"https://x/pull/7","base":{"ref":"main"}},
	"sender":{"id":1,"login":"octocat"}}`)

func TestFeedback_OriginStoredWithTheFire(t *testing.T) {
	tests := []struct {
		name      string
		feedback  bool
		cond      map[string][]string
		eventType string
		want      int
	}{
		{"a matched delivery stores its origin", true, nil, "pull_request", 1},
		{"feedback off stores none", false, nil, "pull_request", 0},
		{"a filtered delivery stores none", true, map[string][]string{"action": {"closed"}}, "pull_request", 0},
		{"an unmatched delivery stores none", true, nil, "issues", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, deps := newTestService(t)
			src := mustSource(t, deps.sources)
			mustTrigger(t, deps.triggers, src.ID, tt.cond, "Review")
			deps.repo.mu.Lock()
			deps.repo.sources[src.ID].Integration = testIntegration
			deps.repo.mu.Unlock()
			svc.SetFeedback(writeRegistry(t, tt.feedback, "https://api.github.com"), nil, nil)

			h := sign(src.Secret, originBody)
			h.Set("X-GitHub-Event", tt.eventType)
			if _, err := svc.Ingest(context.Background(), src.ID, h, originBody); err != nil {
				t.Fatalf("Ingest: %v", err)
			}
			deps.repo.mu.Lock()
			defer deps.repo.mu.Unlock()
			if len(deps.repo.origins) != tt.want {
				t.Fatalf("origins = %d, want %d", len(deps.repo.origins), tt.want)
			}
			if tt.want == 1 {
				o := deps.repo.origins[0]
				if o.Origin.Kind != integrations.OriginCheck || o.Origin.Subject != "42#7" || o.Integration != testIntegration ||
					o.Provider != "github" || o.Origin.ID == "" || o.DeliveryID != deps.repo.deliveries[0].ID {
					t.Errorf("origin = %+v", o)
				}
			}
		})
	}
}

func TestApplyRunEvent(t *testing.T) {
	type step struct {
		event    events.Type
		phase    integrations.Phase
		outcome  integrations.Outcome
		schedule bool
	}
	tests := []struct {
		name  string
		steps []step
	}{
		{"a run that succeeds", []step{
			{events.RunCreated, integrations.PhaseQueued, "", true},
			{events.RunStarted, integrations.PhaseWorking, integrations.OutcomeSuccess, true},
			{events.RunIdle, integrations.PhaseWaiting, integrations.OutcomeSuccess, true},
			{events.RunCompleted, integrations.PhaseEnded, integrations.OutcomeSuccess, true},
		}},
		{"an errored turn before idle", []step{
			{events.RunStarted, integrations.PhaseWorking, integrations.OutcomeSuccess, true},
			{events.RunErrored, integrations.PhaseWorking, integrations.OutcomeFailure, false},
			{events.RunIdle, integrations.PhaseWaiting, integrations.OutcomeFailure, true},
			{events.RunResumed, integrations.PhaseWorking, integrations.OutcomeSuccess, true},
			{events.RunIdle, integrations.PhaseWaiting, integrations.OutcomeSuccess, true},
		}},
		{"a guardrail pause before idle", []step{
			{events.RunStarted, integrations.PhaseWorking, integrations.OutcomeSuccess, true},
			{events.RunGuardrailPaused, integrations.PhaseWorking, integrations.OutcomeActionRequired, false},
			{events.RunIdle, integrations.PhaseWaiting, integrations.OutcomeActionRequired, true},
			{events.RunCompleted, integrations.PhaseEnded, integrations.OutcomeActionRequired, true},
		}},
		{"a failed run", []step{{events.RunFailed, integrations.PhaseEnded, integrations.OutcomeFailure, true}}},
		{"an exhausted budget", []step{{events.RunBudgetExhausted, integrations.PhaseEnded, integrations.OutcomeActionRequired, true}}},
		{"a terminated run", []step{{events.RunTerminated, integrations.PhaseEnded, integrations.OutcomeCancelled, true}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var r integrations.RunState
			for _, s := range tt.steps {
				handled, schedule := applyRunEvent(s.event, &r)
				if !handled || schedule != s.schedule || r.Phase != s.phase || r.Outcome != s.outcome {
					t.Fatalf("after %s: %s/%s schedule %v, want %s/%s schedule %v", s.event, r.Phase, r.Outcome, schedule, s.phase, s.outcome, s.schedule)
				}
			}
		})
	}
	if handled, _ := applyRunEvent(events.RunMessageReceived, &integrations.RunState{}); handled {
		t.Error("a message event changed the run's state")
	}
}

// followStore is an in-memory feedbackFollowStore over one origin.
type followStore struct {
	ids      []string
	state    integrations.OriginState
	schedule bool
}

func (s *followStore) RunFeedbackOrigins(context.Context, string, string, string, string) ([]string, error) {
	return s.ids, nil
}

func (s *followStore) FeedbackOriginID(context.Context, string) (string, bool, error) {
	return "o1", len(s.ids) > 0, nil
}

func (s *followStore) UpdateFeedbackState(_ context.Context, _ string, apply func(*integrations.OriginState) (bool, bool)) error {
	_, s.schedule = apply(&s.state)
	return nil
}

type runReaderStub struct{ run agentsclient.RunFeedback }

func (r runReaderStub) GetRun(context.Context, string, string, string) (agentsclient.RunFeedback, error) {
	return r.run, nil
}

func runEnvelope(t events.Type, runID string) []byte {
	b, _ := json.Marshal(map[string]any{"type": t, "koratenant": testTenant, "data": map[string]any{
		"entity": events.RunPayload{ID: runID, Agent: "code-reviewer", DeliveryID: "d1", TriggerID: "tr1"},
	}})
	return b
}

func TestFeedbackFollower(t *testing.T) {
	summary := "Reviewed the change."
	store := &followStore{ids: []string{"o1"}}
	f := NewFeedbackFollower(store, runReaderStub{run: agentsclient.RunFeedback{Agent: "code-reviewer", State: "completed", Summary: &summary, CostUSD: 0.042}},
		func(context.Context) (string, error) { return "system-tok", nil }, "https://console.example", silentLogger())
	ctx := context.Background()

	if err := f.HandleEvent(ctx, runEnvelope(events.RunStarted, "r1")); err != nil {
		t.Fatal(err)
	}
	want := integrations.RunState{RunID: "r1", Agent: "code-reviewer", URL: "https://console.example/agents/code-reviewer/runs/r1",
		Phase: integrations.PhaseWorking, Outcome: integrations.OutcomeSuccess}
	if len(store.state.Runs) != 1 || store.state.Runs[0] != want || !store.schedule {
		t.Fatalf("state = %+v schedule %v, want %+v scheduled", store.state.Runs, store.schedule, want)
	}
	if err := f.HandleEvent(ctx, runEnvelope(events.RunCompleted, "r1")); err != nil {
		t.Fatal(err)
	}
	if r := store.state.Runs[0]; r.Phase != integrations.PhaseEnded || r.Summary != summary || r.Cost != "$0.0420" {
		t.Errorf("ended run = %+v, want the summary and cost", r)
	}

	// A superseded agent's runs take no later event.
	store.state.SupersededBy, store.state.SupersededAgents, store.schedule = "def456", []string{"code-reviewer"}, false
	if err := f.HandleEvent(ctx, runEnvelope(events.RunStarted, "r2")); err != nil {
		t.Fatal(err)
	}
	if len(store.state.Runs) != 1 || store.schedule {
		t.Errorf("superseded origin changed: %+v", store.state)
	}
}

func TestFeedbackFollower_StartedKeepsAFollowedRun(t *testing.T) {
	store := &followStore{ids: []string{"o1"}}
	f := NewFeedbackFollower(store, runReaderStub{run: agentsclient.RunFeedback{Agent: "code-reviewer", State: "idle"}},
		func(context.Context) (string, error) { return "system-tok", nil }, "https://console.example", silentLogger())
	f.started(context.Background(), testTenant, "d1", "r1")
	if len(store.state.Runs) != 1 || store.state.Runs[0].Phase != integrations.PhaseWaiting || !store.schedule {
		t.Fatalf("joined run = %+v, want it waiting and scheduled", store.state.Runs)
	}
	store.state.Runs[0].Phase = integrations.PhaseEnded
	f.started(context.Background(), testTenant, "d1", "r1")
	if store.state.Runs[0].Phase != integrations.PhaseEnded {
		t.Errorf("started replaced the state the follower set")
	}
}

// writeStore records what the writer stored.
type writeStore struct {
	mu         sync.Mutex
	writes     []feedbackWrite
	dropped    []string
	superseded []string
	// due are handed out perClaim at a time (one by default), and claims
	// counts the claims.
	due      []feedbackOrigin
	perClaim int
	claims   int
	// threadMessages are the run messages other origins of the thread posted.
	threadMessages map[string]string
}

func (s *writeStore) ClaimFeedbackOrigins(context.Context, int, time.Duration) ([]feedbackOrigin, error) {
	s.claims++
	n := min(max(s.perClaim, 1), len(s.due))
	out := s.due[:n]
	s.due = s.due[n:]
	return out, nil
}

func (s *writeStore) RecordFeedbackWrite(_ context.Context, w feedbackWrite) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writes = append(s.writes, w)
	return nil
}

func (s *writeStore) ThreadRunMessages(context.Context, feedbackOrigin) (map[string]string, error) {
	return s.threadMessages, nil
}

func (s *writeStore) DropFeedbackWrite(_ context.Context, id string) error {
	s.dropped = append(s.dropped, id)
	return nil
}

func (s *writeStore) SupersedeFeedbackOrigins(_ context.Context, _ feedbackOrigin, agents []string, sha string) error {
	s.superseded = append(append(s.superseded, sha), agents...)
	return nil
}

type mintStub struct {
	err         error
	permissions map[string]string
}

func (m *mintStub) MintNarrowedToken(_ context.Context, _, _ string, permissions map[string]string) (egressgateway.Token, error) {
	m.permissions = permissions
	return egressgateway.Token{Token: "installation-token"}, m.err
}

func pendingCheck(attempts int) feedbackOrigin {
	return feedbackOrigin{
		TenantID: testTenant, DeliveryID: "d1", Integration: testIntegration, Provider: "github", Attempts: attempts,
		Origin: integrations.Origin{ID: "o1", Kind: integrations.OriginCheck, Subject: "42#7",
			Fields: map[string]string{"repository": "example-org/api", "head_sha": "abc123", "id": "7"}},
		Desired: &integrations.OriginState{Runs: []integrations.RunState{{RunID: "r1", Agent: "code-reviewer", Phase: integrations.PhaseQueued}}},
	}
}

// A reaction is settled only when every run ended: a waiting run is followed by
// more run events.
func TestFeedbackSettled(t *testing.T) {
	origin := func(kind integrations.OriginKind, phases ...integrations.Phase) feedbackOrigin {
		o := feedbackOrigin{Origin: integrations.Origin{Kind: kind}, Desired: &integrations.OriginState{}}
		for _, p := range phases {
			o.Desired.Runs = append(o.Desired.Runs, integrations.RunState{Phase: p})
		}
		return o
	}
	tests := []struct {
		name string
		o    feedbackOrigin
		want bool
	}{
		{"every check run completed", origin(integrations.OriginCheck, integrations.PhaseEnded, integrations.PhaseWaiting), true},
		{"a check run in progress", origin(integrations.OriginCheck, integrations.PhaseEnded, integrations.PhaseWorking), false},
		{"every reaction run ended", origin(integrations.OriginReaction, integrations.PhaseEnded), true},
		{"a reaction run waiting", origin(integrations.OriginReaction, integrations.PhaseEnded, integrations.PhaseWaiting), false},
		{"no runs", origin(integrations.OriginReaction), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := settled(tt.o); got != tt.want {
				t.Errorf("settled = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestFeedbackWriter(t *testing.T) {
	now := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	tests := []struct {
		name       string
		status     int
		header     string
		feedback   bool
		mintErr    error
		attempts   int
		phase      integrations.Phase
		outcome    string
		reason     string
		retryAfter time.Duration
	}{
		{name: "written", status: http.StatusCreated, feedback: true, outcome: feedbackWritten},
		{name: "a 5xx retries with backoff", status: http.StatusBadGateway, feedback: true, attempts: 1, outcome: feedbackFailed, reason: "upstream_error", retryAfter: 20 * time.Second},
		{name: "a rate limit retries after Retry-After", status: http.StatusTooManyRequests, header: "30", feedback: true, outcome: feedbackFailed, reason: "rate_limited", retryAfter: 30 * time.Second},
		{name: "a 403 does not retry", status: http.StatusForbidden, feedback: true, outcome: feedbackFailed, reason: "permission_denied"},
		{name: "a 404 does not retry", status: http.StatusNotFound, feedback: true, outcome: feedbackFailed, reason: "not_found"},
		{name: "a 422 does not retry", status: http.StatusUnprocessableEntity, feedback: true, outcome: feedbackFailed, reason: "upstream_error"},
		{name: "the last attempt does not retry", status: http.StatusInternalServerError, feedback: true, attempts: 5, outcome: feedbackFailed, reason: "upstream_error"},
		{name: "a completed check retries past the last attempt", status: http.StatusInternalServerError, feedback: true, attempts: 5, phase: integrations.PhaseEnded, outcome: feedbackFailed, reason: "upstream_error", retryAfter: 320 * time.Second},
		{name: "a waiting check retries past the last attempt with capped backoff", status: http.StatusBadGateway, feedback: true, attempts: 40, phase: integrations.PhaseWaiting, outcome: feedbackFailed, reason: "upstream_error", retryAfter: 30 * time.Minute},
		{name: "a completed check does not retry a 403", status: http.StatusForbidden, feedback: true, attempts: 5, phase: integrations.PhaseEnded, outcome: feedbackFailed, reason: "permission_denied"},
		{name: "an unavailable mint retries", feedback: true, mintErr: fmt.Errorf("%w: status 503", egressgateway.ErrUnavailable), outcome: feedbackFailed, reason: "mint_failed", retryAfter: 10 * time.Second},
		{name: "a refused mint does not retry", feedback: true, mintErr: fmt.Errorf("%w: status 409", egressgateway.ErrUnexpectedStatus), outcome: feedbackFailed, reason: "mint_failed"},
		{name: "feedback off drops the write", feedback: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests++
				if tt.header != "" {
					w.Header().Set("Retry-After", tt.header)
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(`{"id": 99}`))
			}))
			defer srv.Close()
			store, mint := &writeStore{}, &mintStub{err: tt.mintErr}
			w := NewFeedbackWriter(store, writeRegistry(t, tt.feedback, srv.URL), mint, "kora", silentLogger())
			w.now = func() time.Time { return now }
			w.client = func(registeredIntegration) *http.Client { return srv.Client() }

			o := pendingCheck(tt.attempts)
			if tt.phase != "" {
				o.Desired.Runs[0].Phase = tt.phase
			}
			w.write(context.Background(), o)

			if !tt.feedback {
				if len(store.dropped) != 1 || len(store.writes) != 0 || requests != 0 {
					t.Fatalf("dropped %v writes %d requests %d, want the write dropped", store.dropped, len(store.writes), requests)
				}
				return
			}
			if len(store.writes) != 1 {
				t.Fatalf("writes = %d", len(store.writes))
			}
			rec := store.writes[0]
			if rec.Outcome != tt.outcome || rec.Reason != tt.reason || rec.Target != "check_run" || len(rec.Runs) != 1 {
				t.Errorf("record = %s/%s target %s runs %d", rec.Outcome, rec.Reason, rec.Target, len(rec.Runs))
			}
			if got := rec.RetryAt; (tt.retryAfter == 0) != (got == nil) || got != nil && !got.Equal(now.Add(tt.retryAfter)) {
				t.Errorf("retry at %v, want %v after now", got, tt.retryAfter)
			}
			if tt.mintErr == nil && mint.permissions["checks"] != "write" {
				t.Errorf("mint permissions = %v, want the feedback permissions", mint.permissions)
			}
			if tt.outcome == feedbackWritten {
				if rec.Origin.Origin.Created["check/code-reviewer"] != "99" {
					t.Errorf("created = %v", rec.Origin.Origin.Created)
				}
				if len(store.superseded) != 2 || store.superseded[0] != "abc123" || store.superseded[1] != "code-reviewer" {
					t.Errorf("superseded = %v, want older origins of the agent superseded by abc123", store.superseded)
				}
			}
		})
	}
}

// A registry that has not been read leaves the write due: the claim lapses
// and the write runs once the registry is read.
func TestFeedbackWriter_ClaimsNothingBeforeTheRegistryIsRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "integrations.json")
	store := &writeStore{due: []feedbackOrigin{pendingCheck(0)}}
	w := NewFeedbackWriter(store, NewIntegrationRegistry(path, silentLogger()), &mintStub{}, "kora", silentLogger())
	w.writeDue(context.Background())
	if store.claims != 0 || len(store.dropped) != 0 || len(store.writes) != 0 {
		t.Fatalf("claims %d dropped %v writes %d, want no claim while the registry is unread", store.claims, store.dropped, len(store.writes))
	}

	// Once a registry file parses, an origin of an integration it lacks is dropped at once.
	if err := os.WriteFile(path, []byte(`[]`), 0o600); err != nil {
		t.Fatal(err)
	}
	w.writeDue(context.Background())
	if store.claims == 0 || len(store.dropped) != 1 {
		t.Errorf("claims %d dropped %v, want the origin claimed and dropped", store.claims, store.dropped)
	}
}

// The registry reads a changed file, and keeps the last good contents when a
// file fails to parse or disappears.
func TestIntegrationRegistry_Reload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "integrations.json")
	reg := NewIntegrationRegistry(path, silentLogger())
	write := func(body string, at time.Time) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	write(`[{"tenant_id":"t-1","name":"a","feedback":true}]`, start)
	if e, ok := reg.get("t-1", "a"); !ok || !e.Feedback {
		t.Fatalf("first read = %+v, %v", e, ok)
	}
	write(`[{"tenant_id":"t-1","name":"a","feedback":false}]`, start.Add(time.Second))
	if e, _ := reg.get("t-1", "a"); e.Feedback {
		t.Error("a changed file was not read again")
	}
	write(`[{"tenant_id":`, start.Add(2*time.Second))
	if _, ok := reg.get("t-1", "a"); !ok || !reg.loaded() {
		t.Error("a file that fails to parse replaced the last good contents")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.get("t-1", "a"); !ok {
		t.Error("a missing file replaced the last good contents")
	}
}

// A claim that returns more than one origin has each of them written, so none
// waits out its lease.
func TestFeedbackWriter_WritesEveryClaimedOrigin(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id": 1}`))
	}))
	defer srv.Close()
	second := pendingCheck(0)
	second.Origin.ID = "o2"
	store := &writeStore{due: []feedbackOrigin{pendingCheck(0), second}, perClaim: 2}
	w := NewFeedbackWriter(store, writeRegistry(t, true, srv.URL), &mintStub{}, "kora", silentLogger())
	w.client = func(registeredIntegration) *http.Client { return srv.Client() }
	w.writeDue(context.Background())
	if len(store.writes) != 2 {
		t.Errorf("writes = %d, want both claimed origins written", len(store.writes))
	}
}

// A Slack write sets the reaction, posts the run's link once, records a
// message event for it, and mints the bot token whole.
func TestFeedbackWriter_SlackMessage(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		_, _ = w.Write([]byte(`{"ok": true, "message_ts": "1700000000.000200"}`))
	}))
	defer srv.Close()
	store, mint := &writeStore{}, &mintStub{}
	w := NewFeedbackWriter(store, writeEntry(t, registeredIntegration{Provider: "slack", Connection: testIntegration, Feedback: true, APIURL: srv.URL}),
		mint, "kora", silentLogger())
	w.client = func(registeredIntegration) *http.Client { return srv.Client() }
	o := feedbackOrigin{
		TenantID: testTenant, DeliveryID: "d1", Integration: testIntegration, Provider: "slack",
		Origin: integrations.Origin{ID: "o1", Kind: integrations.OriginReaction, Subject: "T1/C1/1700000000.000100",
			Fields: map[string]string{"channel": "C1", "ts": "1700000000.000100", "sender": "U1"}},
		Desired: &integrations.OriginState{Runs: []integrations.RunState{{RunID: "r1", Agent: "helper", Phase: integrations.PhaseWorking, Outcome: integrations.OutcomeSuccess}}},
	}

	w.write(context.Background(), o)
	o.Origin = store.writes[0].Origin.Origin
	o.Desired.Runs[0].Phase = integrations.PhaseWaiting
	w.write(context.Background(), o)

	first, second := store.writes[0], store.writes[1]
	if first.Outcome != feedbackWritten || first.Target != "reaction" || len(first.Messages) != 1 || first.Messages[0].RunID != "r1" {
		t.Errorf("first write = %s target %s messages %v, want the reaction and one message", first.Outcome, first.Target, first.Messages)
	}
	if len(second.Messages) != 0 {
		t.Errorf("second write messages = %v, want none", second.Messages)
	}
	want := "/reactions.add,/chat.postEphemeral,/reactions.remove,/reactions.add"
	if got := strings.Join(paths, ","); got != want {
		t.Errorf("requests = %s, want %s", got, want)
	}
	if mint.permissions != nil {
		t.Errorf("mint permissions = %v, want none", mint.permissions)
	}
}

// A thread gets one run link per run: a reply that joins a run the thread
// already linked posts nothing, and a reply that starts a new run posts its link.
func TestFeedbackWriter_SlackThreadLinkOncePerRun(t *testing.T) {
	tests := []struct {
		name         string
		run          string
		wantMessages int
		wantRequests string
	}{
		{"a joined reply on a linked run", "r1", 0, "/reactions.add"},
		{"a reply that starts a new run", "r2", 1, "/reactions.add,/chat.postEphemeral"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var paths []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				paths = append(paths, r.URL.Path)
				_, _ = w.Write([]byte(`{"ok": true, "message_ts": "1700000000.000300"}`))
			}))
			defer srv.Close()
			store := &writeStore{threadMessages: map[string]string{integrations.CreatedMessagePrefix + "r1": "1700000000.000200"}}
			w := NewFeedbackWriter(store, writeEntry(t, registeredIntegration{Provider: "slack", Connection: testIntegration, Feedback: true, APIURL: srv.URL}),
				&mintStub{}, "kora", silentLogger())
			w.client = func(registeredIntegration) *http.Client { return srv.Client() }

			w.write(context.Background(), feedbackOrigin{
				TenantID: testTenant, DeliveryID: "d2", Integration: testIntegration, Provider: "slack",
				Origin: integrations.Origin{ID: "o2", Kind: integrations.OriginReaction, Subject: "T1/C1/1700000000.000150", Thread: "T1/C1/1700000000.000100",
					Fields: map[string]string{"channel": "C1", "ts": "1700000000.000150", "thread_ts": "1700000000.000100", "sender": "U1"}},
				Desired: &integrations.OriginState{Runs: []integrations.RunState{{RunID: tt.run, Agent: "helper", Phase: integrations.PhaseWorking, Outcome: integrations.OutcomeSuccess}}},
			})

			rec := store.writes[0]
			if rec.Outcome != feedbackWritten || len(rec.Messages) != tt.wantMessages {
				t.Errorf("write = %s messages %v, want %d messages", rec.Outcome, rec.Messages, tt.wantMessages)
			}
			if got := strings.Join(paths, ","); got != tt.wantRequests {
				t.Errorf("requests = %s, want %s", got, tt.wantRequests)
			}
		})
	}
}

// An integration with no connection, such as Slack without a bot token, gets no feedback.
func TestFeedbackFor_NoConnection(t *testing.T) {
	reg := writeEntry(t, registeredIntegration{Provider: "slack", Feedback: true})
	if _, _, ok := feedbackFor(reg, testTenant, testIntegration); ok {
		t.Error("feedbackFor = ok, want no feedback without a connection")
	}
}

// A link Slack refuses is recorded as a failed message write.
func TestFeedbackWriter_SlackMessageFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/chat.postEphemeral" {
			_, _ = w.Write([]byte(`{"ok": false, "error": "user_not_in_channel"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok": true}`))
	}))
	defer srv.Close()
	store := &writeStore{}
	w := NewFeedbackWriter(store, writeEntry(t, registeredIntegration{Provider: "slack", Connection: testIntegration, Feedback: true, APIURL: srv.URL}),
		&mintStub{}, "kora", silentLogger())
	w.client = func(registeredIntegration) *http.Client { return srv.Client() }
	w.write(context.Background(), feedbackOrigin{
		TenantID: testTenant, DeliveryID: "d1", Integration: testIntegration, Provider: "slack",
		Origin:  integrations.Origin{ID: "o1", Kind: integrations.OriginReaction, Fields: map[string]string{"channel": "C1", "ts": "1.1", "sender": "U1"}},
		Desired: &integrations.OriginState{Runs: []integrations.RunState{{RunID: "r1", Agent: "helper", Phase: integrations.PhaseWorking}}},
	})
	rec := store.writes[0]
	if rec.Target != "message" || rec.Outcome != feedbackFailed || rec.Reason != "not_found" || rec.Origin.Origin.Created["reaction"] != "eyes" {
		t.Errorf("record = %s %s/%s created %v", rec.Target, rec.Outcome, rec.Reason, rec.Origin.Origin.Created)
	}
}
