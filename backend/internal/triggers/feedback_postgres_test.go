package triggers

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	jwt "github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// seedFeedback stores a delivery with an origin on supersede group group.
func seedFeedback(t *testing.T, r *postgresRepository, tenant, sourceID, group string, replaces bool, order ...string) string {
	t.Helper()
	ctx := context.Background()
	d := &Delivery{ID: uuid.NewString(), TenantID: tenant, SourceID: sourceID, ProviderDeliveryID: uuid.NewString(), Status: StatusVerified}
	if _, err := r.InsertDelivery(ctx, d); err != nil {
		t.Fatalf("InsertDelivery: %v", err)
	}
	f := deliveryFeedback{Integration: testIntegration, Origin: integrations.Origin{Fields: map[string]string{"id": "7"}, Supersede: group, Replaces: replaces}}
	if len(order) > 0 {
		f.Order = order[0]
	}
	if err := r.SetDeliveryFeedback(ctx, tenant, d.ID, f); err != nil {
		t.Fatalf("SetDeliveryFeedback: %v", err)
	}
	return d.ID
}

func seedOutcome(t *testing.T, r *postgresRepository, tenant, deliveryID, triggerID, status string, runID string) {
	t.Helper()
	if err := r.InsertDeliveryRun(context.Background(), &DeliveryRun{
		ID: uuid.NewString(), TenantID: tenant, DeliveryID: deliveryID, TriggerID: triggerID, Status: status, RunID: &runID,
	}); err != nil {
		t.Fatalf("InsertDeliveryRun: %v", err)
	}
}

// loadFeedback reads a delivery's feedback and due time.
func loadFeedback(t *testing.T, r *postgresRepository, id string) (deliveryFeedback, *time.Time) {
	t.Helper()
	var doc []byte
	var due *time.Time
	if err := r.pool.QueryRow(context.Background(), `SELECT feedback, feedback_due_at FROM trigger_deliveries WHERE id = $1`, id).Scan(&doc, &due); err != nil {
		t.Fatal(err)
	}
	var f deliveryFeedback
	if doc != nil {
		if err := json.Unmarshal(doc, &f); err != nil {
			t.Fatal(err)
		}
	}
	return f, due
}

func settleFeedback(t *testing.T, r *postgresRepository, ids ...string) {
	t.Helper()
	for _, id := range ids {
		if _, err := r.pool.Exec(context.Background(), `UPDATE trigger_deliveries SET feedback_due_at = NULL WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
}

// A run event writes the view on its starting and joined deliveries, due only
// on a change, and a failed turn sticks until a start or resume.
func TestPostgres_MarkRunFeedback(t *testing.T) {
	r, tenant := testRepo(t)
	ctx := context.Background()
	src := seedSource(t, r, tenant)
	run := uuid.NewString()
	started := seedFeedback(t, r, tenant, src.ID, "", false)
	joined := seedFeedback(t, r, tenant, src.ID, "", false)
	seedOutcome(t, r, tenant, joined, "trig-b", RunStatusJoined, run)
	other := seedFeedback(t, r, tenant, src.ID, "", false)
	settleFeedback(t, r, started, joined, other)

	idle := runEntry{Agent: "reviewer", State: "idle", StartedAt: "2026-12-07T09:00:00Z"}
	if err := r.MarkRunFeedback(ctx, tenant, run, started, idle, turnChange{Set: integrations.OutcomeFailure}); err != nil {
		t.Fatalf("MarkRunFeedback: %v", err)
	}
	for id, wantStarted := range map[string]bool{started: true, joined: false} {
		f, due := loadFeedback(t, r, id)
		got := f.Runs[run]
		if due == nil || got.State != "idle" || got.Outcome != "failure" || got.Agent != "reviewer" || got.Started != wantStarted {
			t.Errorf("delivery %s: run %+v due %v, want the failed idle run, started %v", id, got, due, wantStarted)
		}
	}
	if f, due := loadFeedback(t, r, other); due != nil || len(f.Runs) != 0 {
		t.Error("a delivery without the run was marked")
	}

	// The same view again marks nothing, and the failed turn sticks.
	settleFeedback(t, r, started, joined)
	if err := r.MarkRunFeedback(ctx, tenant, run, started, idle, turnChange{}); err != nil {
		t.Fatal(err)
	}
	if _, due := loadFeedback(t, r, started); due != nil {
		t.Error("an unchanged view made the delivery due")
	}
	active := runEntry{Agent: "reviewer", State: "active", StartedAt: idle.StartedAt}
	if err := r.MarkRunFeedback(ctx, tenant, run, started, active, turnChange{Clear: true}); err != nil {
		t.Fatal(err)
	}
	if f, due := loadFeedback(t, r, started); due == nil || f.Runs[run].Outcome != "" || !f.Runs[run].Started {
		t.Errorf("run = %+v due %v, want the outcome cleared and due", f.Runs[run], due)
	}
	if err := r.MarkRunFeedback(ctx, "test-"+uuid.NewString(), run, other, active, turnChange{}); err != nil {
		t.Fatal(err)
	}
	if f, _ := loadFeedback(t, r, other); len(f.Runs) != 0 {
		t.Error("another tenant wrote a run")
	}
}

// A joined delivery takes the run's view from the delivery that started it,
// or a queued view when that has none, once.
func TestPostgres_SeedRunFeedback(t *testing.T) {
	r, tenant := testRepo(t)
	ctx := context.Background()
	src := seedSource(t, r, tenant)
	run := uuid.NewString()
	started := seedFeedback(t, r, tenant, src.ID, "", false)
	seedOutcome(t, r, tenant, started, "trig-a", RunStatusDispatched, run)
	if err := r.MarkRunFeedback(ctx, tenant, run, started, runEntry{Agent: "reviewer", State: "idle"}, turnChange{Set: integrations.OutcomeFailure}); err != nil {
		t.Fatal(err)
	}
	joined := seedFeedback(t, r, tenant, src.ID, "", false)
	settleFeedback(t, r, joined)
	if err := r.SeedRunFeedback(ctx, tenant, joined, run, "", false); err != nil {
		t.Fatal(err)
	}
	if f, due := loadFeedback(t, r, joined); due == nil || f.Runs[run] != (runEntry{Agent: "reviewer", State: "idle", Outcome: "failure"}) {
		t.Errorf("joined run = %+v due %v, want the starter's view, not started", f.Runs[run], due)
	}
	settleFeedback(t, r, joined)
	if err := r.SeedRunFeedback(ctx, tenant, joined, run, "", false); err != nil {
		t.Fatal(err)
	}
	if _, due := loadFeedback(t, r, joined); due != nil {
		t.Error("a second seed marked the delivery due")
	}
	fresh := seedFeedback(t, r, tenant, src.ID, "", false)
	other := uuid.NewString()
	if err := r.SeedRunFeedback(ctx, tenant, fresh, other, "triage", true); err != nil {
		t.Fatal(err)
	}
	if f, _ := loadFeedback(t, r, fresh); f.Runs[other] != (runEntry{Agent: "triage", State: "pending", Started: true}) {
		t.Errorf("seeded run = %+v, want a queued run of the trigger's agent, started", f.Runs[other])
	}
}

// A run seeded before or after the origin's capture ends up on the delivery:
// a capture keeps a fast worker's dispatched and joined runs.
func TestPostgres_CaptureKeepsEarlierRuns(t *testing.T) {
	r, tenant := testRepo(t)
	ctx := context.Background()
	src := seedSource(t, r, tenant)
	tr := seedPendingTrigger(t, r, tenant, src.ID, "rev", 1)
	origin := deliveryFeedback{Integration: testIntegration, Origin: integrations.Origin{Fields: map[string]string{"id": "7"}}}
	starter := seedFeedback(t, r, tenant, src.ID, "", false)
	run, joinedRun := uuid.NewString(), uuid.NewString()
	seedOutcome(t, r, tenant, starter, tr.ID, RunStatusDispatched, joinedRun)
	if err := r.MarkRunFeedback(ctx, tenant, joinedRun, starter, runEntry{Agent: "a", State: "idle"}, turnChange{}); err != nil {
		t.Fatal(err)
	}

	for _, seedFirst := range []bool{true, false} {
		d := &Delivery{ID: uuid.NewString(), TenantID: tenant, SourceID: src.ID, ProviderDeliveryID: uuid.NewString(), Status: StatusVerified}
		if _, err := r.InsertDelivery(ctx, d); err != nil {
			t.Fatal(err)
		}
		seed := func() {
			seedOutcome(t, r, tenant, d.ID, tr.ID, RunStatusDispatched, run)
			seedOutcome(t, r, tenant, d.ID, tr.ID, RunStatusJoined, joinedRun)
			for _, s := range []struct {
				id      string
				started bool
			}{{run, true}, {joinedRun, false}} {
				if err := r.SeedRunFeedback(ctx, tenant, d.ID, s.id, "a", s.started); err != nil {
					t.Fatal(err)
				}
			}
		}
		if seedFirst {
			seed()
		}
		if err := r.SetDeliveryFeedback(ctx, tenant, d.ID, origin); err != nil {
			t.Fatal(err)
		}
		if !seedFirst {
			seed()
		}
		f, due := loadFeedback(t, r, d.ID)
		if due == nil || f.Fields["id"] != "7" || f.Runs[run] != (runEntry{Agent: "a", State: "pending", Started: true}) ||
			f.Runs[joinedRun] != (runEntry{Agent: "a", State: "idle"}) {
			t.Errorf("seed first %v: feedback = %+v due %v, want the origin with both runs", seedFirst, f, due)
		}
		run = uuid.NewString()
	}
}

// A replacing delivery supersedes the older origins of its group only, and a
// replay of an older push is stored superseded itself.
func TestPostgres_SupersedeFeedback(t *testing.T) {
	r, tenant := testRepo(t)
	src := seedSource(t, r, tenant)
	older := seedFeedback(t, r, tenant, src.ID, "42#7", false, "2026-12-07T09:00:00Z")
	otherPR := seedFeedback(t, r, tenant, src.ID, "42#8", false, "2026-12-07T09:00:00Z")
	settleFeedback(t, r, older, otherPR)
	newer := seedFeedback(t, r, tenant, src.ID, "42#7", true, "2026-12-07T09:05:00Z")
	if f, due := loadFeedback(t, r, older); !f.Superseded || due == nil {
		t.Errorf("older = %+v due %v, want superseded and due", f.Origin, due)
	}
	if f, due := loadFeedback(t, r, otherPR); f.Superseded || due != nil {
		t.Error("another pull request was superseded")
	}
	replay := seedFeedback(t, r, tenant, src.ID, "42#7", true, "2026-12-07T09:01:00Z")
	if f, _ := loadFeedback(t, r, newer); f.Superseded {
		t.Error("a replay of an older push superseded the newer one")
	}
	if f, _ := loadFeedback(t, r, replay); !f.Superseded {
		t.Error("the replay of an older push was not stored superseded")
	}
}

// A record keeps the state and the next attempt, stays due after a run change
// during the render, and records an event for a failure only.
func TestPostgres_RecordFeedback(t *testing.T) {
	r, tenant := testRepo(t)
	ctx := context.Background()
	src := seedSource(t, r, tenant)
	id := seedFeedback(t, r, tenant, src.ID, "", false)
	if _, err := r.pool.Exec(ctx, `DELETE FROM event_outbox WHERE tenant_id = $1`, tenant); err != nil {
		t.Fatal(err)
	}
	due := func() feedbackOrigin {
		all, err := r.DueFeedback(ctx, 1000)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range all {
			if o.DeliveryID == id {
				return o
			}
		}
		t.Fatal("the delivery is not due")
		return feedbackOrigin{}
	}

	read := due()
	if err := r.RecordFeedback(ctx, feedbackWrite{Origin: read, State: integrations.State{"reaction": "777"}}); err != nil {
		t.Fatal(err)
	}
	if f, at := loadFeedback(t, r, id); at != nil || f.State["reaction"] != "777" || f.Fields["id"] != "7" {
		t.Errorf("feedback = %+v due %v, want the state kept and settled", f, at)
	}
	if evs := outbox(t, ctx, r, tenant); len(evs) != 0 {
		t.Errorf("events = %+v, want none for a written render", evs)
	}

	if _, err := r.pool.Exec(ctx, `UPDATE trigger_deliveries SET feedback_due_at = now() WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	read = due()
	if _, err := r.pool.Exec(ctx, `UPDATE trigger_deliveries SET feedback_due_at = now() + interval '1 second' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	retry := time.Now().Add(time.Minute)
	if err := r.RecordFeedback(ctx, feedbackWrite{Origin: read, RetryAt: &retry, Provider: "github", Reason: "unavailable"}); err != nil {
		t.Fatal(err)
	}
	if _, at := loadFeedback(t, r, id); at == nil || at.Sub(retry).Abs() < 30*time.Second {
		t.Errorf("due %v, want the run change's time kept", at)
	}
	evs := outbox(t, ctx, r, tenant)
	if len(evs) != 1 || evs[0].Type != events.FeedbackWrite || evs[0].Entity["reason"] != "unavailable" || evs[0].Entity["delivery_id"] != id {
		t.Errorf("events = %+v, want one failed write", evs)
	}
	if _, err := r.pool.Exec(ctx, `UPDATE trigger_deliveries SET feedback_due_at = now() - interval '1 second' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	read = due()
	if err := r.RecordFeedback(ctx, feedbackWrite{Origin: read, RetryAt: &retry, Reason: "unavailable"}); err != nil {
		t.Fatal(err)
	}
	if _, at := loadFeedback(t, r, id); at == nil || at.Sub(retry).Abs() > time.Millisecond {
		t.Errorf("due %v, want the retry %v", at, retry)
	}
	if evs := outbox(t, ctx, r, tenant); len(evs) != 1 {
		t.Errorf("events = %d, want a repeat of one failure recorded once", len(evs))
	}
}

// A failure streak records one event per reason, and a written render ends the streak.
func TestPostgres_RecordFeedbackOncePerStreak(t *testing.T) {
	r, tenant := testRepo(t)
	ctx := context.Background()
	id := seedFeedback(t, r, tenant, seedSource(t, r, tenant).ID, "", false)
	for _, reason := range []string{"unavailable", "unavailable", "mint_failed", "", "unavailable"} {
		if _, err := r.pool.Exec(ctx, `UPDATE trigger_deliveries SET feedback_due_at = now() - interval '1 second' WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
		all, err := r.DueFeedback(ctx, 1000)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(all, func(o feedbackOrigin) bool { return o.DeliveryID == id })
		if i < 0 {
			t.Fatal("the delivery is not due")
		}
		w := feedbackWrite{Origin: all[i], Reason: reason}
		if reason != "" {
			w.RetryAt = new(time.Now().Add(time.Minute))
		}
		if err := r.RecordFeedback(ctx, w); err != nil {
			t.Fatal(err)
		}
		if f, _ := loadFeedback(t, r, id); f.Failed != reason {
			t.Errorf("after %q failed = %q", reason, f.Failed)
		}
	}
	var reasons []string
	for _, ev := range outbox(t, ctx, r, tenant) {
		if ev.Type == events.FeedbackWrite {
			reasons = append(reasons, ev.Entity["reason"].(string))
		}
	}
	if !slices.Equal(reasons, []string{"unavailable", "mint_failed", "unavailable"}) {
		t.Errorf("recorded %v, want one event per streak and reason", reasons)
	}
}

// A press reads the agent of a run on a delivery with feedback of the
// tenant's integration, and the delivery and trigger that started the run. A
// delivery of another integration or tenant is not found. The press event
// names the presser as its principal.
func TestPostgres_PressTarget(t *testing.T) {
	r, tenant := testRepo(t)
	ctx := context.Background()
	src := seedSource(t, r, tenant)
	run := uuid.NewString()
	started := seedFeedback(t, r, tenant, src.ID, "", false)
	seedOutcome(t, r, tenant, started, "trig-a", RunStatusDispatched, run)
	joined := seedFeedback(t, r, tenant, src.ID, "", false)
	seedOutcome(t, r, tenant, joined, "trig-b", RunStatusJoined, run)
	if err := r.MarkRunFeedback(ctx, tenant, run, started, runEntry{Agent: "reviewer", State: "active"}, turnChange{}); err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{started, joined} {
		got, found, err := r.PressTarget(ctx, tenant, testIntegration, id, run)
		if err != nil || !found || got != (pressTarget{Agent: "reviewer", State: "active", DeliveryID: started, TriggerID: "trig-a"}) {
			t.Errorf("PressTarget(%s) = %+v, %v, %v, want the run and its starting delivery", id, got, found, err)
		}
	}
	if got, found, err := r.PressTarget(ctx, tenant, testIntegration, started, uuid.NewString()); err != nil || !found || got != (pressTarget{}) {
		t.Errorf("PressTarget of another run = %+v, %v, %v, want found with no run", got, found, err)
	}
	for _, c := range []struct{ tenant, integration string }{{tenant, "github-other"}, {"other-" + tenant, testIntegration}} {
		if _, found, err := r.PressTarget(ctx, c.tenant, c.integration, started, run); err != nil || found {
			t.Errorf("PressTarget from %s/%s = %v, %v, want not found", c.tenant, c.integration, found, err)
		}
	}

	if _, err := r.pool.Exec(ctx, `DELETE FROM event_outbox WHERE tenant_id = $1`, tenant); err != nil {
		t.Fatal(err)
	}
	presser := &token.PlatformClaims{RegisteredClaims: jwt.RegisteredClaims{Subject: "usr-dana"},
		Kora: token.KoraClaims{PrincipalType: token.PrincipalTypeHuman, TenantID: tenant}}
	press := events.FeedbackActionPayload{Integration: testIntegration, DeliveryID: started, RunID: run, Action: "stop", Outcome: "stopped"}
	if err := r.RecordFeedbackAction(token.WithClaims(ctx, presser), tenant, "reviewer", press); err != nil {
		t.Fatal(err)
	}
	var principal string
	if err := r.pool.QueryRow(ctx, `SELECT envelope->>'koraprincipal' FROM event_outbox WHERE tenant_id = $1`, tenant).Scan(&principal); err != nil {
		t.Fatal(err)
	}
	evs := outbox(t, ctx, r, tenant)
	if len(evs) != 1 || evs[0].Type != events.FeedbackAction || evs[0].Agent != "reviewer" || evs[0].Entity["outcome"] != "stopped" || principal != "usr-dana" {
		t.Errorf("events = %+v, principal %q, want one press by usr-dana", evs, principal)
	}
}
