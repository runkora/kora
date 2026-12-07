package triggers

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/integrations"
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

// A run event writes the run's view on the delivery that started it and on
// the deliveries that joined it, and makes each due only when its view
// changed. A failed turn's outcome sticks until a start or a resume. Another
// tenant and a delivery that holds no run of it are left alone.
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

// A delivery that replaces its group marks the group's origins of a lower
// order superseded and due, and leaves other groups alone. A replay of an
// older push supersedes nothing newer and is stored superseded itself.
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

// A record keeps the state, and a run change during the render keeps the
// delivery due. Without one the next attempt becomes the retry time, or none.
// Only a failure records an event.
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
}
