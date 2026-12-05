package triggers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// A reply that joins an idle run gets its state while the run works, whatever
// the order of the resume event and the joined row.
func TestPostgres_FeedbackJoinedReplyIsWrittenWhileTheRunWorks(t *testing.T) {
	for _, resumeFirst := range []bool{true, false} {
		r, tenant := testRepo(t)
		ctx := context.Background()
		src := seedSource(t, r, tenant)
		run := uuid.NewString()
		first := seedOrigin(t, r, tenant, src.ID, integrations.OriginReaction)
		seedOutcome(t, r, tenant, first.DeliveryID, "trig-a", RunStatusDispatched, &run, nil)
		reply := seedOrigin(t, r, tenant, src.ID, integrations.OriginReaction)
		for _, o := range []feedbackOrigin{first, reply} {
			fields, _ := json.Marshal(map[string]any{"fields": map[string]string{"repository": "example-org/api", "on": "/issues/comments/{id}/reactions", "id": "1"}})
			if _, err := r.pool.Exec(ctx, `UPDATE trigger_feedback_origins SET origin = $2 WHERE id = $1`, o.Origin.ID, fields); err != nil {
				t.Fatal(err)
			}
		}

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id": 7}`))
		}))
		registry := writeTenantRegistry(t, tenant, true, srv.URL)
		follower := NewFeedbackFollower(r, runReaderStub{run: agentsclient.RunFeedback{Agent: "rev", State: "active"}},
			func(context.Context) (string, error) { return "tok", nil }, "https://console.example", silentLogger())
		writer := NewFeedbackWriter(r, registry, &mintStub{}, "kora", silentLogger())
		writer.client = func(registeredIntegration) *http.Client { return srv.Client() }
		event := func(t events.Type) []byte {
			b, _ := json.Marshal(map[string]any{"type": t, "koratenant": tenant, "data": map[string]any{
				"entity": events.RunPayload{ID: run, Agent: "rev", DeliveryID: first.DeliveryID, TriggerID: "trig-a"}}})
			return b
		}
		_ = follower.HandleEvent(ctx, event(events.RunStarted))
		_ = follower.HandleEvent(ctx, event(events.RunIdle))
		writer.writeDue(ctx)

		join := func() {
			seedOutcome(t, r, tenant, reply.DeliveryID, "trig-a", RunStatusJoined, &run, nil)
			follower.started(ctx, tenant, reply.DeliveryID, run)
		}
		if resumeFirst {
			_ = follower.HandleEvent(ctx, event(events.RunResumed))
			join()
		} else {
			join()
			_ = follower.HandleEvent(ctx, event(events.RunResumed))
		}
		writer.writeDue(ctx)

		srv.Close()
		var reported []byte
		if err := r.pool.QueryRow(ctx, `SELECT reported FROM trigger_feedback_origins WHERE id = $1`, reply.Origin.ID).Scan(&reported); err != nil {
			t.Fatal(err)
		}
		var state integrations.OriginState
		_ = json.Unmarshal(reported, &state)
		if len(state.Runs) != 1 || state.Runs[0].Phase != integrations.PhaseWorking {
			t.Errorf("resume first %v: the joined reply reported %s, want its run working", resumeFirst, reported)
		}
	}
}
