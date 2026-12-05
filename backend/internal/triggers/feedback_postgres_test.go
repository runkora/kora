package triggers

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"time"

	jwt "github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// seedOrigin stores a delivery and its origin of kind.
func seedOrigin(t *testing.T, r *postgresRepository, tenant, sourceID string, kind integrations.OriginKind) feedbackOrigin {
	t.Helper()
	ctx := context.Background()
	d := &Delivery{ID: uuid.NewString(), TenantID: tenant, SourceID: sourceID, ProviderDeliveryID: uuid.NewString(), Status: StatusVerified}
	if _, err := r.InsertDelivery(ctx, d); err != nil {
		t.Fatalf("InsertDelivery: %v", err)
	}
	o := feedbackOrigin{
		TenantID: tenant, DeliveryID: d.ID, Integration: testIntegration, Provider: "github",
		Origin: integrations.Origin{ID: uuid.NewString(), Kind: kind, Subject: "42#7", Fields: map[string]string{"head_sha": "sha-" + d.ID[:6]}},
	}
	if err := r.InsertFeedbackOrigin(ctx, &o); err != nil {
		t.Fatalf("InsertFeedbackOrigin: %v", err)
	}
	return o
}

func seedOutcome(t *testing.T, r *postgresRepository, tenant, deliveryID, triggerID, status string, runID, supersededBy *string) {
	t.Helper()
	if err := r.InsertDeliveryRun(context.Background(), &DeliveryRun{
		ID: uuid.NewString(), TenantID: tenant, DeliveryID: deliveryID, TriggerID: triggerID, Status: status, RunID: runID, SupersededBy: supersededBy,
	}); err != nil {
		t.Fatalf("InsertDeliveryRun: %v", err)
	}
}

func seedKey(t *testing.T, r *postgresRepository, tenant, deliveryID, triggerID string) {
	t.Helper()
	if err := r.InsertDeliveryKey(context.Background(), &DeliveryKey{DeliveryID: deliveryID, TenantID: tenant, TriggerID: triggerID, Key: "example-org/api#7"}); err != nil {
		t.Fatalf("InsertDeliveryKey: %v", err)
	}
}

// A run's origins are its own delivery, its dispatched and joined deliveries,
// and the reaction origins of every step of a coalescing chain folded into one
// of them. A check origin in the chain and a fire the replace overflow mode
// displaced are not.
func TestPostgres_RunFeedbackOrigins(t *testing.T) {
	r, tenant := testRepo(t)
	ctx := context.Background()
	src := seedSource(t, r, tenant)
	run := "run-" + uuid.NewString()

	dispatched := seedOrigin(t, r, tenant, src.ID, integrations.OriginCheck)
	seedOutcome(t, r, tenant, dispatched.DeliveryID, "trig-a", RunStatusDispatched, &run, nil)
	joined := seedOrigin(t, r, tenant, src.ID, integrations.OriginReaction)
	seedOutcome(t, r, tenant, joined.DeliveryID, "trig-b", RunStatusJoined, &run, nil)

	folded := seedOrigin(t, r, tenant, src.ID, integrations.OriginReaction)
	seedKey(t, r, tenant, folded.DeliveryID, "trig-a")
	seedOutcome(t, r, tenant, folded.DeliveryID, "trig-a", RunStatusSuperseded, nil, &dispatched.DeliveryID)
	foldedTwice := seedOrigin(t, r, tenant, src.ID, integrations.OriginReaction)
	seedKey(t, r, tenant, foldedTwice.DeliveryID, "trig-a")
	seedOutcome(t, r, tenant, foldedTwice.DeliveryID, "trig-a", RunStatusSuperseded, nil, &folded.DeliveryID)
	foldedCheck := seedOrigin(t, r, tenant, src.ID, integrations.OriginCheck)
	seedKey(t, r, tenant, foldedCheck.DeliveryID, "trig-a")
	seedOutcome(t, r, tenant, foldedCheck.DeliveryID, "trig-a", RunStatusSuperseded, nil, &dispatched.DeliveryID)

	replaced := seedOrigin(t, r, tenant, src.ID, integrations.OriginReaction)
	seedOutcome(t, r, tenant, replaced.DeliveryID, "trig-a", RunStatusSuperseded, nil, &dispatched.DeliveryID)
	otherTrigger := seedOrigin(t, r, tenant, src.ID, integrations.OriginReaction)
	seedKey(t, r, tenant, otherTrigger.DeliveryID, "trig-c")
	seedOutcome(t, r, tenant, otherTrigger.DeliveryID, "trig-c", RunStatusSuperseded, nil, &dispatched.DeliveryID)
	seedOrigin(t, r, tenant, src.ID, integrations.OriginReaction)

	got, err := r.RunFeedbackOrigins(ctx, tenant, run, "", "")
	if err != nil {
		t.Fatalf("RunFeedbackOrigins: %v", err)
	}
	want := []string{dispatched.Origin.ID, joined.Origin.ID, folded.Origin.ID, foldedTwice.Origin.ID}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("origins = %v, want %v", got, want)
	}

	// The run's own delivery is an origin before its dispatched row exists.
	early := seedOrigin(t, r, tenant, src.ID, integrations.OriginCheck)
	if got, _ := r.RunFeedbackOrigins(ctx, tenant, "run-"+uuid.NewString(), early.DeliveryID, "trig-a"); len(got) != 1 || got[0] != early.Origin.ID {
		t.Errorf("origins of an undispatched run = %v, want its delivery's", got)
	}
	if got, _ := r.RunFeedbackOrigins(ctx, "test-"+uuid.NewString(), run, early.DeliveryID, "trig-a"); len(got) != 0 {
		t.Errorf("another tenant read origins %v", got)
	}
}

func state(runs ...integrations.RunState) func(*integrations.OriginState) (bool, bool) {
	return func(s *integrations.OriginState) (bool, bool) {
		s.Runs = runs
		return true, true
	}
}

func dueAt(t *testing.T, r *postgresRepository, id string) *time.Time {
	t.Helper()
	var due *time.Time
	if err := r.pool.QueryRow(context.Background(), `SELECT due_at FROM trigger_feedback_origins WHERE id = $1`, id).Scan(&due); err != nil {
		t.Fatal(err)
	}
	return due
}

// One writer claims a due origin, and the claim holds it until the write is recorded.
func TestPostgres_FeedbackWriterClaim(t *testing.T) {
	r, tenant := testRepo(t)
	ctx := context.Background()
	src := seedSource(t, r, tenant)
	o := seedOrigin(t, r, tenant, src.ID, integrations.OriginCheck)
	if err := r.UpdateFeedbackState(ctx, o.Origin.ID, state(integrations.RunState{RunID: "r1", Agent: "rev", Phase: integrations.PhaseQueued})); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var claimed []feedbackOrigin
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			got := claimOwnFeedback(t, r, tenant)
			mu.Lock()
			defer mu.Unlock()
			claimed = append(claimed, got...)
		})
	}
	wg.Wait()
	if len(claimed) != 1 || claimed[0].Origin.ID != o.Origin.ID || claimed[0].Desired == nil || claimed[0].Desired.Runs[0].RunID != "r1" {
		t.Fatalf("claimed = %+v, want the origin once", claimed)
	}
	if due := dueAt(t, r, o.Origin.ID); due == nil || time.Until(*due) < 30*time.Second {
		t.Errorf("due_at = %v, want the lease ahead", due)
	}

	// A state that arrives during the write keeps the lease.
	if err := r.UpdateFeedbackState(ctx, o.Origin.ID, state(integrations.RunState{RunID: "r1", Agent: "rev", Phase: integrations.PhaseWorking})); err != nil {
		t.Fatal(err)
	}
	if again := claimOwnFeedback(t, r, tenant); slices.ContainsFunc(again, func(c feedbackOrigin) bool { return c.Origin.ID == o.Origin.ID }) {
		t.Error("a held origin was claimed again")
	}
}

// A newer state replaces an unsent one, the write of the older state leaves
// the newer one due, and the write of the newest clears it.
func TestPostgres_FeedbackUnsentStateReplaced(t *testing.T) {
	r, tenant := testRepo(t)
	ctx := context.Background()
	src := seedSource(t, r, tenant)
	o := seedOrigin(t, r, tenant, src.ID, integrations.OriginReaction)
	runID := uuid.NewString()
	queued := integrations.RunState{RunID: runID, Agent: "rev", Phase: integrations.PhaseQueued}
	working := integrations.RunState{RunID: runID, Agent: "rev", Phase: integrations.PhaseWorking, Outcome: integrations.OutcomeSuccess}

	_ = r.UpdateFeedbackState(ctx, o.Origin.ID, state(queued))
	_ = r.UpdateFeedbackState(ctx, o.Origin.ID, state(working))
	claimed := claimOne(t, r, o.Origin.ID)
	if claimed.Desired.Runs[0] != working {
		t.Fatalf("claimed %+v, want only the latest state", claimed.Desired)
	}

	ended := integrations.RunState{RunID: runID, Agent: "rev", Phase: integrations.PhaseEnded, Outcome: integrations.OutcomeSuccess}
	_ = r.UpdateFeedbackState(ctx, o.Origin.ID, state(ended))
	claimed.Origin.Created = map[string]string{"reaction": "9"}
	if err := r.RecordFeedbackWrite(ctx, feedbackWrite{Origin: claimed, Target: "reaction", Outcome: feedbackWritten, Runs: claimed.Desired.Runs, Messages: claimed.Desired.Runs}); err != nil {
		t.Fatalf("RecordFeedbackWrite: %v", err)
	}
	next := claimOne(t, r, o.Origin.ID)
	if next.Desired.Runs[0] != ended || next.Reported.Runs[0] != working || next.Origin.Created["reaction"] != "9" {
		t.Fatalf("after the write: desired %+v reported %+v created %v", next.Desired, next.Reported, next.Origin.Created)
	}
	if err := r.RecordFeedbackWrite(ctx, feedbackWrite{Origin: next, Target: "reaction", Outcome: feedbackWritten, Runs: next.Desired.Runs}); err != nil {
		t.Fatal(err)
	}
	var desiredNull bool
	if err := r.pool.QueryRow(ctx, `SELECT desired IS NULL FROM trigger_feedback_origins WHERE id = $1`, o.Origin.ID).Scan(&desiredNull); err != nil {
		t.Fatal(err)
	}
	if !desiredNull || dueAt(t, r, o.Origin.ID) != nil {
		t.Error("the sent state is still unsent")
	}
	written := map[any]int{}
	for _, ev := range outbox(t, ctx, r, tenant) {
		if ev.Type == events.FeedbackWrite && ev.Entity["outcome"] == feedbackWritten && ev.Entity["run_id"] == runID {
			written[ev.Entity["target"]]++
		}
	}
	if written["reaction"] != 2 || written["message"] != 1 {
		t.Errorf("write events by target = %v, want one reaction per write and one message", written)
	}

	// A retry keeps the state unsent and counts the attempt; a final failure
	// clears due_at until the next run event.
	_ = r.UpdateFeedbackState(ctx, o.Origin.ID, state(working))
	failing := claimOne(t, r, o.Origin.ID)
	retryAt := time.Now().Add(time.Hour)
	_ = r.RecordFeedbackWrite(ctx, feedbackWrite{Origin: failing, Target: "reaction", Outcome: feedbackFailed, Reason: "upstream_error", RetryAt: &retryAt})
	if due := dueAt(t, r, o.Origin.ID); due == nil || due.Sub(retryAt).Abs() > time.Second {
		t.Errorf("retry due_at = %v, want %v", due, retryAt)
	}
	_ = r.RecordFeedbackWrite(ctx, feedbackWrite{Origin: failing, Target: "reaction", Outcome: feedbackFailed, Reason: "permission_denied"})
	if due := dueAt(t, r, o.Origin.ID); due != nil {
		t.Errorf("failed write due_at = %v, want none", due)
	}
}

// claimOwnFeedback claims the tenant's due origins and gives back the claims it took
// on other tenants' origins: the claim is not tenant-scoped, and another test
// run on the same database must keep its own.
func claimOwnFeedback(t *testing.T, r *postgresRepository, tenant string) []feedbackOrigin {
	t.Helper()
	ctx := context.Background()
	got, err := r.ClaimFeedbackOrigins(ctx, 1000, time.Minute)
	if err != nil {
		t.Error(err)
		return nil
	}
	var own []feedbackOrigin
	var foreign []string
	for _, o := range got {
		if o.TenantID == tenant {
			own = append(own, o)
		} else {
			foreign = append(foreign, o.Origin.ID)
		}
	}
	if _, err := r.pool.Exec(ctx, `UPDATE trigger_feedback_origins SET due_at = now() WHERE id = ANY($1)`, foreign); err != nil {
		t.Error(err)
	}
	return own
}

// claimOne makes an origin due and claims it. It tries again while another
// test run on the same database holds the claim for a moment.
func claimOne(t *testing.T, r *postgresRepository, id string) feedbackOrigin {
	t.Helper()
	ctx := context.Background()
	for range 50 {
		var tenant string
		if err := r.pool.QueryRow(ctx, `UPDATE trigger_feedback_origins SET due_at = now() WHERE id = $1 RETURNING tenant_id`, id).Scan(&tenant); err != nil {
			t.Fatal(err)
		}
		for _, o := range claimOwnFeedback(t, r, tenant) {
			if o.Origin.ID == id {
				return o
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("origin %s was not claimed", id)
	return feedbackOrigin{}
}

// A newer check origin's first run of an agent supersedes the older check
// origins of the same subject with that agent, and no other.
func TestPostgres_SupersedeFeedbackOrigins(t *testing.T) {
	r, tenant := testRepo(t)
	ctx := context.Background()
	src := seedSource(t, r, tenant)
	older := seedOrigin(t, r, tenant, src.ID, integrations.OriginCheck)
	otherAgent := seedOrigin(t, r, tenant, src.ID, integrations.OriginCheck)
	sameCommit := seedOrigin(t, r, tenant, src.ID, integrations.OriginCheck)
	newer := seedOrigin(t, r, tenant, src.ID, integrations.OriginCheck)
	_ = r.UpdateFeedbackState(ctx, older.Origin.ID, state(
		integrations.RunState{RunID: "r1", Agent: "rev", Phase: integrations.PhaseWorking},
		integrations.RunState{RunID: "r3", Agent: "triage", Phase: integrations.PhaseWorking}))
	_ = r.UpdateFeedbackState(ctx, otherAgent.Origin.ID, state(integrations.RunState{RunID: "r2", Agent: "triage", Phase: integrations.PhaseWorking}))
	_ = r.UpdateFeedbackState(ctx, sameCommit.Origin.ID, state(integrations.RunState{RunID: "r4", Agent: "rev", Phase: integrations.PhaseWorking}))
	if _, err := r.pool.Exec(ctx, `UPDATE trigger_feedback_origins SET origin = jsonb_set(origin, '{fields,head_sha}', '"def456"') WHERE id = $1`, sameCommit.Origin.ID); err != nil {
		t.Fatal(err)
	}

	var created time.Time
	if err := r.pool.QueryRow(ctx, `SELECT created_at FROM trigger_feedback_origins WHERE id = $1`, newer.Origin.ID).Scan(&created); err != nil {
		t.Fatal(err)
	}
	newer.CreatedAt = created
	if err := r.SupersedeFeedbackOrigins(ctx, newer, []string{"rev"}, "def456"); err != nil {
		t.Fatalf("SupersedeFeedbackOrigins: %v", err)
	}
	got := claimOne(t, r, older.Origin.ID)
	if got.Desired.SupersededBy != "def456" || !slices.Equal(got.Desired.SupersededAgents, []string{"rev"}) || len(got.Desired.Runs) != 2 {
		t.Errorf("older origin = %+v, want rev superseded by def456 with every run kept", got.Desired)
	}
	if got := claimOne(t, r, otherAgent.Origin.ID); len(got.Desired.SupersededAgents) != 0 {
		t.Errorf("an origin of another agent was superseded: %+v", got.Desired)
	}
	if got := claimOne(t, r, sameCommit.Origin.ID); len(got.Desired.SupersededAgents) != 0 {
		t.Errorf("an origin on the same commit was superseded: %+v", got.Desired)
	}

	// A second supersede of the same agent changes nothing; another agent is added.
	_ = r.SupersedeFeedbackOrigins(ctx, newer, []string{"rev", "triage"}, "fed789")
	got = claimOne(t, r, older.Origin.ID)
	if !slices.Equal(got.Desired.SupersededAgents, []string{"rev", "triage"}) {
		t.Errorf("superseded agents = %v, want rev then triage", got.Desired.SupersededAgents)
	}
}

// A press reads its origin, check suite and dispatch within the tenant only,
// and records the presser as the actor.
func TestPostgres_FeedbackPress(t *testing.T) {
	r, tenant := testRepo(t)
	ctx := context.Background()
	src := seedSource(t, r, tenant)
	other := "test-" + uuid.NewString()
	run := uuid.NewString()

	o := seedOrigin(t, r, tenant, src.ID, integrations.OriginCheck)
	o.Origin.Created = map[string]string{"check/rev": "555", integrations.CreatedCheckSuite: "900"}
	if err := r.RecordFeedbackWrite(ctx, feedbackWrite{Origin: o, Outcome: feedbackWritten}); err != nil {
		t.Fatalf("RecordFeedbackWrite: %v", err)
	}
	seedOutcome(t, r, tenant, o.DeliveryID, "trig-a", RunStatusJoined, &run, nil)
	seedOutcome(t, r, tenant, o.DeliveryID, "trig-b", RunStatusDispatched, &run, nil)

	if got, err := r.FeedbackOrigin(ctx, tenant, o.Origin.ID); err != nil || got == nil || got.DeliveryID != o.DeliveryID {
		t.Errorf("FeedbackOrigin = %+v, %v", got, err)
	}
	if got, err := r.FeedbackOrigin(ctx, other, o.Origin.ID); err != nil || got != nil {
		t.Errorf("another tenant's FeedbackOrigin = %+v, %v, want none", got, err)
	}
	for _, tc := range []struct {
		tenant, integration, suite string
		want                       bool
	}{
		{tenant, testIntegration, "900", true},
		{tenant, testIntegration, "901", false},
		{tenant, "github-other", "900", false},
		{other, testIntegration, "900", false},
	} {
		if got, err := r.FeedbackSuiteOwned(ctx, tc.tenant, tc.integration, tc.suite); err != nil || got != tc.want {
			t.Errorf("FeedbackSuiteOwned(%s, %s) = %v, %v, want %v", tc.integration, tc.suite, got, err, tc.want)
		}
	}
	if d, trig, found, err := r.RunDispatch(ctx, tenant, run); err != nil || !found || d != o.DeliveryID || trig != "trig-b" {
		t.Errorf("RunDispatch = %q, %q, %v, %v, want the dispatched row", d, trig, found, err)
	}
	if _, _, found, err := r.RunDispatch(ctx, other, run); err != nil || found {
		t.Errorf("another tenant's RunDispatch = %v, %v, want none", found, err)
	}

	presser := &token.PlatformClaims{RegisteredClaims: jwt.RegisteredClaims{Subject: "usr-dana"},
		Kora: token.KoraClaims{PrincipalType: token.PrincipalTypeHuman, TenantID: tenant}}
	if err := r.RecordFeedbackAction(token.WithClaims(ctx, presser), feedbackAction{
		TenantID: tenant, Integration: testIntegration, DeliveryID: o.DeliveryID, Action: integrations.ActionStop,
		RunID: run, Agent: "rev", ExternalUserID: "7", UserID: "usr-dana", Outcome: pressStopped,
	}); err != nil {
		t.Fatalf("RecordFeedbackAction: %v", err)
	}
	var principal, principalType, outcome string
	if err := r.pool.QueryRow(ctx, `
		SELECT envelope->>'koraprincipal', envelope->>'koraprincipaltype', envelope->'data'->'entity'->>'outcome'
		FROM event_outbox WHERE tenant_id = $1 AND type = $2`, tenant, string(events.FeedbackAction)).Scan(&principal, &principalType, &outcome); err != nil {
		t.Fatalf("read the press event: %v", err)
	}
	if principal != "usr-dana" || principalType != events.PrincipalUser || outcome != pressStopped {
		t.Errorf("press event by %s %s, outcome %s", principalType, principal, outcome)
	}
}

// The run messages of a thread are the message keys of its other origins,
// and never those of the origin itself or of another thread.
func TestPostgres_ThreadRunMessages(t *testing.T) {
	r, tenant := testRepo(t)
	ctx := context.Background()
	src := seedSource(t, r, tenant)
	seed := func(thread string, created map[string]string) feedbackOrigin {
		o := seedOrigin(t, r, tenant, src.ID, integrations.OriginReaction)
		o.Origin.Thread, o.Origin.Created = thread, created
		origin, _ := json.Marshal(o.Origin)
		if _, err := r.pool.Exec(ctx, `UPDATE trigger_feedback_origins SET origin = $2 WHERE id = $1`, o.Origin.ID, origin); err != nil {
			t.Fatal(err)
		}
		return o
	}
	thread := "T1/C1/" + uuid.NewString()
	seed(thread, map[string]string{"reaction": "eyes", integrations.CreatedMessagePrefix + "r1": "1.2"})
	seed("T1/C1/"+uuid.NewString(), map[string]string{integrations.CreatedMessagePrefix + "r2": "2.2"})
	own := seed(thread, map[string]string{integrations.CreatedMessagePrefix + "r3": "1.4"})

	got, err := r.ThreadRunMessages(ctx, own)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[integrations.CreatedMessagePrefix+"r1"] != "1.2" {
		t.Errorf("ThreadRunMessages = %v, want only r1's message", got)
	}
}
