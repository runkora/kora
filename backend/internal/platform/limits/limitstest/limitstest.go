// Package limitstest holds the test support the tenant limit tests share: the
// registry fake, the reader of recorded limit events, the concurrent create
// check and the check of a refusal body. It is imported by tests only.
package limitstest

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/limits"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

// Limits is a registry fake that serves the limits of the tenants in it. A
// tenant that is not in the map has no entry, as in the real registry.
type Limits map[string]declarative.Limits

// TenantLimits returns the limits declared for the tenant.
func (f Limits) TenantLimits(tenantID string) (declarative.Limits, bool) {
	l, ok := f[tenantID]
	return l, ok
}

// TenantIDs returns the tenants in the map in sorted order.
func (f Limits) TenantIDs() []string {
	ids := make([]string, 0, len(f))
	for id := range f {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// Events returns the limit events a tenant recorded, as type and payload.
// Event ids are UUIDv7 for a threshold and a hash for a refusal, so the store
// order says nothing about which came first. Thresholds come first by used
// count, then refusals, which is the order the tests assert.
func Events(t *testing.T, pool *storage.Pool, tenant string) (types []events.Type, payloads []events.LimitPayload) {
	t.Helper()
	rows, err := pool.Query(context.Background(), `
		SELECT envelope FROM (
		    SELECT envelope FROM event_outbox WHERE tenant_id = $1
		    UNION ALL SELECT envelope FROM events WHERE tenant_id = $1) e
		ORDER BY envelope->>'id'`, tenant)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		t.Fatal(err)
	}
	type found struct {
		typ     events.Type
		payload events.LimitPayload
	}
	var all []found
	for _, b := range raw {
		var env events.Envelope
		if err := json.Unmarshal(b, &env); err != nil {
			t.Fatal(err)
		}
		if env.Type != events.LimitThresholdCrossed && env.Type != events.LimitExceeded {
			continue
		}
		entity, err := json.Marshal(env.Data.Entity)
		if err != nil {
			t.Fatal(err)
		}
		var p events.LimitPayload
		if err := json.Unmarshal(entity, &p); err != nil {
			t.Fatal(err)
		}
		all = append(all, found{env.Type, p})
	}
	slices.SortStableFunc(all, func(a, b found) int {
		if ra, rb := a.typ == events.LimitExceeded, b.typ == events.LimitExceeded; ra != rb {
			if ra {
				return 1
			}
			return -1
		}
		return cmp.Compare(a.payload.Used, b.payload.Used)
	})
	for _, e := range all {
		types, payloads = append(types, e.typ), append(payloads, e.payload)
	}
	return types, payloads
}

// RunConcurrentCreates runs attempts creates at once and holds that exactly max
// are admitted and the rest refused with a limit refusal. create receives the
// index of the attempt.
func RunConcurrentCreates(t *testing.T, attempts, max int, create func(i int) error) {
	t.Helper()
	var admitted, refused atomic.Int32
	var wg sync.WaitGroup
	for i := range attempts {
		wg.Go(func() {
			switch err := create(i); {
			case err == nil:
				admitted.Add(1)
			case errors.Is(err, limits.ErrLimitExceeded):
				refused.Add(1)
			default:
				t.Errorf("create: %v", err)
			}
		})
	}
	wg.Wait()
	if int(admitted.Load()) != max || int(refused.Load()) != attempts-max {
		t.Errorf("admitted %d and refused %d of %d, want %d and %d", admitted.Load(), refused.Load(), attempts, max, attempts-max)
	}
}

// AssertRefusalBody holds that rec is the 403 refusal of a count limit with the
// given limit name and message.
func AssertRefusalBody(t *testing.T, rec *httptest.ResponseRecorder, limit, message string) {
	t.Helper()
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d body %s, want 403", rec.Code, rec.Body.String())
	}
	var out api.APIError
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Code != api.ErrCodeLimitExceeded || out.Message != message || out.Details["limit"] != limit {
		t.Errorf("body = %+v, want %s %q", out, limit, message)
	}
}
