package triggers

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/runkora/kora/backend/internal/platform/events"
)

// A source's integration and a delivery's sender round-trip through their
// columns. The matched person's display name is read from the tenant's own
// profiles, and a failed fire's event carries the match.
func TestPostgres_DeliverySender(t *testing.T) {
	r, tenant := testRepo(t)
	ctx := context.Background()
	s := seedSource(t, r, tenant)
	if got, _ := r.GetSource(ctx, tenant, s.ID); got.Integration != "" {
		t.Errorf("integration = %q on a standalone source", got.Integration)
	}
	s.Integration = "github-example-org"
	if err := r.UpdateSource(ctx, s); err != nil {
		t.Fatalf("UpdateSource: %v", err)
	}
	if got, _ := r.GetSourceByID(ctx, s.ID); got.Integration != "github-example-org" {
		t.Errorf("integration = %q, want it stored", got.Integration)
	}

	user, elsewhere := "usr-"+uuid.NewString()[:8], "usr-"+uuid.NewString()[:8]
	byEmail, bySubject := "usr-"+uuid.NewString()[:8], "usr-"+uuid.NewString()[:8]
	t.Cleanup(func() {
		_, _ = r.pool.Exec(ctx, `DELETE FROM user_profiles WHERE tenant_id = ANY($1)`, []string{tenant, "other-" + tenant})
	})
	// Identity names a profile with no name by its email, then its subject.
	if _, err := r.pool.Exec(ctx, `INSERT INTO user_profiles (id, tenant_id, email, display_name) VALUES
		($1, $2, 'dana.lee@example.org', 'Dana Lee'), ($3, $4, 'elsewhere@example.org', 'Someone Elsewhere'),
		($5, $2, 'kim.wells@example.org', 'kim.wells@example.org'), ($6, $2, '', $6)`,
		user, tenant, elsewhere, "other-"+tenant, byEmail, bySubject); err != nil {
		t.Fatal(err)
	}

	insert := func(sender *DeliverySender) *Delivery {
		t.Helper()
		d := &Delivery{
			ID: uuid.NewString(), TenantID: tenant, SourceID: s.ID, Kind: KindWebhook, Status: StatusVerified,
			ProviderDeliveryID: uuid.NewString(), Sender: sender,
		}
		if _, err := r.InsertDelivery(ctx, d); err != nil {
			t.Fatalf("InsertDelivery: %v", err)
		}
		return d
	}
	stored := func(id string) *DeliverySender {
		t.Helper()
		d, err := r.GetDelivery(ctx, tenant, id)
		if err != nil {
			t.Fatalf("GetDelivery: %v", err)
		}
		return d.Sender
	}

	if got := stored(insert(nil).ID); got != nil {
		t.Errorf("sender = %+v on a delivery that names nobody", got)
	}

	// At ingest the row holds the outside account. The match is written once identity answers.
	d := insert(&DeliverySender{ExternalID: "583231", Name: "dana-lee"})
	if got := stored(d.ID); got == nil || *got != (DeliverySender{ExternalID: "583231", Name: "dana-lee"}) {
		t.Errorf("sender before the lookup = %+v", got)
	}
	if err := r.SetDeliverySender(ctx, d.ID, DeliverySender{UserID: user, Match: "link"}); err != nil {
		t.Fatalf("SetDeliverySender: %v", err)
	}
	want := DeliverySender{ExternalID: "583231", Name: "dana-lee", UserID: user, UserName: "Dana Lee", Match: "link"}
	if got := stored(d.ID); got == nil || *got != want {
		t.Errorf("sender = %+v, want %+v", got, want)
	}

	// The list reads the same columns. A user of another tenant has no name here,
	// and neither has a person whose profile holds only the subject. An email name shows.
	foreign := insert(&DeliverySender{ExternalID: "U1", UserID: elsewhere, Match: "email"})
	unmatched := insert(&DeliverySender{ExternalID: "999", Name: "stranger", Match: "none"})
	emailNamed := insert(&DeliverySender{ExternalID: "U2", Name: "kim", UserID: byEmail, Match: "email"})
	subjectNamed := insert(&DeliverySender{ExternalID: "U3", Name: "sam", UserID: bySubject, Match: "link"})
	page, _, err := r.ListDeliveries(ctx, tenant, DeliveryFilter{SourceID: s.ID, Limit: 10, OmitPayload: true})
	if err != nil {
		t.Fatalf("ListDeliveries: %v", err)
	}
	listed := map[string]*DeliverySender{}
	for _, row := range page {
		listed[row.ID] = row.Sender
	}
	for id, w := range map[string]DeliverySender{
		d.ID:            want,
		foreign.ID:      {ExternalID: "U1", UserID: elsewhere, Match: "email"},
		unmatched.ID:    {ExternalID: "999", Name: "stranger", Match: "none"},
		emailNamed.ID:   {ExternalID: "U2", Name: "kim", UserID: byEmail, UserName: "kim.wells@example.org", Match: "email"},
		subjectNamed.ID: {ExternalID: "U3", Name: "sam", UserID: bySubject, Match: "link"},
	} {
		if got := listed[id]; got == nil || *got != w {
			t.Errorf("listed sender = %+v, want %+v", got, w)
		}
	}

	if _, err := r.pool.Exec(ctx, `INSERT INTO trigger_deliveries (id, tenant_id, kind, status, sender_external_id, sender_match)
		VALUES ($1, $2, 'webhook', 'verified', 'x', 'sso')`, uuid.NewString(), tenant); err == nil {
		t.Error("a sender_match outside link, email and none was stored")
	}

	tr := seedPendingTrigger(t, r, tenant, s.ID, "fail", 4)
	if _, err := r.pool.Exec(ctx, `DELETE FROM event_outbox WHERE tenant_id = $1`, tenant); err != nil {
		t.Fatal(err)
	}
	inDiscardedTx(t, r, func(ctx context.Context) {
		if err := r.RecordDispatchFailure(ctx, &DeliveryRun{
			ID: uuid.NewString(), TenantID: tenant, DeliveryID: d.ID, TriggerID: tr.ID, TriggerName: tr.Name,
			Status: RunStatusDenied, Error: new("forbidden"),
		}, "forbidden"); err != nil {
			t.Fatalf("RecordDispatchFailure: %v", err)
		}
		got := outbox(t, ctx, r, tenant)
		if len(got) != 1 || got[0].Type != events.DeliveryDenied {
			t.Fatalf("events = %v", types(got))
		}
		if e := got[0].Entity; e["started_by_user_id"] != user || e["sender_external_id"] != "583231" || e["sender_match"] != "link" {
			t.Errorf("denied event = %+v, want the sender fields", e)
		}
	})
}

// sender_user keeps the deliveries matched to one person, newest first, across pages.
func TestPostgres_DeliverySenderUserFilter(t *testing.T) {
	r, tenant := testRepo(t)
	ctx := context.Background()
	s := seedSource(t, r, tenant)
	base := time.Now().UTC().Truncate(time.Second)
	var want []string
	for i, user := range []string{"usr-a", "usr-b", "usr-a", "", "usr-a"} {
		var sender *DeliverySender
		if user != "" {
			sender = &DeliverySender{ExternalID: "x-" + user, UserID: user, Match: "link"}
		}
		d := &Delivery{
			ID: uuid.NewString(), TenantID: tenant, SourceID: s.ID, Kind: KindWebhook, Status: StatusVerified,
			ProviderDeliveryID: uuid.NewString(), Sender: sender, ReceivedAt: base.Add(time.Duration(i) * time.Minute),
		}
		if _, err := r.InsertDelivery(ctx, d); err != nil {
			t.Fatalf("InsertDelivery: %v", err)
		}
		if user == "usr-a" {
			want = append([]string{d.ID}, want...)
		}
	}
	got := walkDeliveries(t, r, tenant, DeliveryFilter{SenderUserID: "usr-a", Limit: 2})
	if !slices.Equal(got, want) {
		t.Errorf("usr-a deliveries = %v, want %v newest first", got, want)
	}
	if got := walkDeliveries(t, r, tenant, DeliveryFilter{SenderUserID: "usr-nobody", Limit: 2}); len(got) != 0 {
		t.Errorf("an unknown person matched %v", got)
	}
}
