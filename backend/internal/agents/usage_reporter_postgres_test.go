package agents

import (
	"context"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/limits"
)

// A threshold event is a standalone outbox row with the limit, the level, the use and the ceiling.
func TestPostgres_PublishLimitThreshold(t *testing.T) {
	r, tenant := testEnvironmentRepo(t)
	ctx := context.Background()

	if err := r.PublishLimitThreshold(ctx, tenant, limits.ConcurrentRuns, limits.Usage{Used: 8, Limit: 10, Level: 80}); err != nil {
		t.Fatal(err)
	}
	types, payloads := limitEvents(t, r, tenant)
	if len(types) != 1 || types[0] != events.LimitThresholdCrossed {
		t.Fatalf("events = %v, want one threshold event", types)
	}
	if want := (events.LimitPayload{Limit: limits.ConcurrentRuns, Level: 80, Used: 8, Max: 10}); payloads[0] != want {
		t.Errorf("payload = %+v, want %+v", payloads[0], want)
	}
}
