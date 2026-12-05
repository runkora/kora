package triggers

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"github.com/runkora/kora/backend/internal/platform/declarative"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/brand"
	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	policyclient "github.com/runkora/kora/backend/internal/platform/clients/policy"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// Compile-time interface checks.
var (
	_ Repository  = (*mockRepository)(nil)
	_ TokenMinter = (*fakeMinter)(nil)
)

// testCipherKey is a fixed 32-byte AES key for deterministic tests.
var testCipherKey = []byte("0123456789abcdef0123456789abcdef")

func silentLogger() logging.Logger { return logging.NewLoggerWithOutput(io.Discard) }

// ── mockRepository ──────────────────────────────────────────────────────────

type mockRepository struct {
	// derived counts DeriveDeliveryStatus calls per delivery.
	derived map[string]int

	// refuseAdmission makes EnqueueWithinCeiling turn a fire away, so a test can
	// assert what the service does with a refusal.
	refuseAdmission bool
	// admissionErr makes EnqueueWithinCeiling fail with an infrastructure error,
	// so a test can tell a refusal apart from a database fault.
	admissionErr error
	// orphaned is what DrainOrphanedPending hands back.
	orphaned []OrphanedPending
	// touched records the id sets passed to TouchPendingClaims, in order.
	touched [][]string

	mu           sync.Mutex
	sources      map[string]*WebhookSource
	triggers     map[string]*Trigger
	deliveries   []*Delivery
	deliveryRuns []*DeliveryRun
	deliveryKeys []*DeliveryKey
	// origins are the feedback origins InsertFeedbackOrigin stored.
	origins []*feedbackOrigin
	// actions are the recorded presses, with the subject of the claims each was recorded under.
	actions      []feedbackAction
	actionActors []string
	// feedbackLookupErr fails the origin and check suite lookups.
	feedbackLookupErr error

	pending    []*pendingRow
	retention  map[string]int          // tenant_id → payload_days
	seenDeliv  map[string]bool         // source_id|provider_delivery_id → seen (dedup)
	replayKeys map[string]replayKeyRow // source_id|body_hash → what was seen

	createSourceErr   error
	createTriggerErr  error
	insertDeliveryErr error
	listTriggersErr   error

	triggerStats map[string]TriggerStats
	tenantStats  TenantTriggerStats
	statsWindow  StatsWindow

	decisions []*RoutingDecision
	// holds records HoldPending calls; holdErr fails them.
	holds   []holdCall
	holdErr error
	// beforeGrantUpdate and beforeUpdate run at the start of UpdateTriggerGrant
	// and UpdateTrigger, so a test can land a concurrent update in between.
	beforeGrantUpdate func()
	beforeUpdate      func()
	// eventCursor is the event consumer's cursor.
	eventCursor int64
}

// LatestJoinKeyRun mirrors the SQL: the newest decision of the trigger with the
// key and a run.
func (m *mockRepository) LatestJoinKeyRun(_ context.Context, tenantID, triggerID, joinKey string) (string, string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.decisions) - 1; i >= 0; i-- {
		d := m.decisions[i]
		if d.TenantID == tenantID && d.TriggerID == triggerID && d.JoinKey != nil && *d.JoinKey == joinKey && d.RunID != nil {
			return *d.RunID, deref(d.AgentTypeID), true, nil
		}
	}
	return "", "", false, nil
}

func (m *mockRepository) InsertRoutingDecision(_ context.Context, d *RoutingDecision) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *d
	m.decisions = append(m.decisions, &cp)
	return nil
}

func (m *mockRepository) StartFieldsByDelivery(_ context.Context, tenantID, triggerID string, deliveryIDs []string) (map[string]map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]map[string]string{}
	for _, d := range m.decisions {
		if d.TenantID != tenantID || d.TriggerID != triggerID || len(d.StartFields) == 0 {
			continue
		}
		for _, id := range deliveryIDs {
			if d.DeliveryID == id {
				out[id] = d.StartFields
			}
		}
	}
	return out, nil
}

// decisionFor returns the decision recorded for a delivery, or nil.
func (m *mockRepository) decisionFor(deliveryID string) *RoutingDecision {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.decisions {
		if d.DeliveryID == deliveryID {
			cp := *d
			return &cp
		}
	}
	return nil
}

func newMockRepository() *mockRepository {
	return &mockRepository{
		sources:    map[string]*WebhookSource{},
		triggers:   map[string]*Trigger{},
		retention:  map[string]int{},
		seenDeliv:  map[string]bool{},
		replayKeys: map[string]replayKeyRow{},
	}
}

func (m *mockRepository) CreateSource(_ context.Context, s *WebhookSource) error {
	if m.createSourceErr != nil {
		return m.createSourceErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *s
	// Mirrors the SQL: the secret a source starts with was issued now, and the
	// timestamps are the database's, not the caller's.
	now := time.Now()
	cp.SecretRotatedAt = &now
	cp.CreatedAt = now
	cp.UpdatedAt = now
	m.sources[s.ID] = &cp
	return nil
}

func (m *mockRepository) GetSource(_ context.Context, tenantID, id string) (*WebhookSource, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sources[id]
	if !ok || s.TenantID != tenantID {
		return nil, ErrSourceNotFound
	}
	cp := *s
	return &cp, nil
}

func (m *mockRepository) GetSourceByID(_ context.Context, id string) (*WebhookSource, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sources[id]
	if !ok {
		return nil, ErrSourceNotFound
	}
	cp := *s
	return &cp, nil
}

func (m *mockRepository) ListSources(_ context.Context, tenantID string) ([]WebhookSource, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []WebhookSource
	for _, s := range m.sources {
		if s.TenantID == tenantID {
			out = append(out, *s)
		}
	}
	return out, nil
}

func (m *mockRepository) UpdateSource(_ context.Context, s *WebhookSource) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	prev, ok := m.sources[s.ID]
	if !ok {
		return ErrSourceNotFound
	}
	cp := *s
	// Mirrors the SQL: the date moves only when the stored secret changes, so
	// an ordinary enable/disable cannot invalidate every older replay.
	cp.SecretRotatedAt = prev.SecretRotatedAt
	if prev.SecretCiphertext != s.SecretCiphertext {
		now := time.Now()
		cp.SecretRotatedAt = &now
	}
	m.sources[s.ID] = &cp
	return nil
}

func (m *mockRepository) DeleteSource(_ context.Context, tenantID, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sources[id]
	if !ok || s.TenantID != tenantID {
		return ErrSourceNotFound
	}
	delete(m.sources, id)
	// Mirrors ON DELETE SET NULL: the source's triggers stay with no source.
	for _, t := range m.triggers {
		if t.SourceID == id {
			t.SourceID = ""
			t.SourceMissing = true
		}
	}
	return nil
}

// openTenants accepts API writes in every tenant except the locked ones.
type openTenants struct{ locked map[string]bool }

func (o openTenants) APIAuthoringEnabled(tenantID string) bool { return !o.locked[tenantID] }

func (m *mockRepository) GetSourceByName(_ context.Context, tenantID, name string) (*WebhookSource, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sources {
		if s.TenantID == tenantID && s.Name == name {
			cp := *s
			return &cp, nil
		}
	}
	return nil, ErrSourceNotFound
}

func (m *mockRepository) ListDeclaredSources(_ context.Context, tenantID string) ([]declarative.Declared, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []declarative.Declared
	for _, s := range m.sources {
		if s.TenantID == tenantID && s.Source == declarative.SourceCRD {
			out = append(out, declarative.Declared{Name: s.Name, UID: s.ResourceUID})
		}
	}
	return out, nil
}

func (m *mockRepository) GetDeclaredTrigger(_ context.Context, tenantID, name string) (*Trigger, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.triggers {
		if t.TenantID == tenantID && t.Name == name && t.Source == declarative.SourceCRD {
			cp := *t
			return &cp, nil
		}
	}
	return nil, ErrTriggerNotFound
}

func (m *mockRepository) TriggerNameTaken(_ context.Context, tenantID, name, source string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.triggers {
		if t.TenantID == tenantID && t.Name == name && cmp.Or(t.Source, declarative.SourceAPI) == source {
			return true, nil
		}
	}
	return false, nil
}

func (m *mockRepository) ListDeclaredTriggers(_ context.Context, tenantID string) ([]declarative.Declared, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []declarative.Declared
	for _, t := range m.triggers {
		if t.TenantID == tenantID && t.Source == declarative.SourceCRD {
			out = append(out, declarative.Declared{Name: t.Name, UID: t.ResourceUID})
		}
	}
	return out, nil
}

// UpdateDeclaredTrigger mirrors the SQL: enabled is kept while the trigger is
// auto-paused, and the runtime counters are never written.
func (m *mockRepository) UpdateDeclaredTrigger(_ context.Context, t *Trigger) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	stored, ok := m.triggers[t.ID]
	if !ok || stored.TenantID != t.TenantID {
		return ErrTriggerNotFound
	}
	cp := *t
	cp.CreatedAt, cp.UpdatedAt = stored.CreatedAt, time.Now()
	cp.ConsecutiveFailures, cp.AutoPausedAt = stored.ConsecutiveFailures, stored.AutoPausedAt
	cp.SourceMissing = cp.Kind == KindWebhook && cp.SourceID == ""
	if stored.AutoPausedAt != nil {
		cp.Enabled = stored.Enabled
	}
	m.triggers[t.ID] = &cp
	return nil
}

func (m *mockRepository) CreateTrigger(_ context.Context, t *Trigger) error {
	if m.createTriggerErr != nil {
		return m.createTriggerErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *t
	// The database stamps these; the mock must too, or code that reasons about
	// a trigger's age (grant propagation) sees every trigger as ancient.
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = time.Now()
		cp.UpdatedAt = cp.CreatedAt
	}
	m.triggers[t.ID] = &cp
	return nil
}

func (m *mockRepository) GetTrigger(_ context.Context, tenantID, id string) (*Trigger, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.triggers[id]
	if !ok || t.TenantID != tenantID {
		return nil, ErrTriggerNotFound
	}
	cp := *t
	cp.PendingCount = m.pendingCountLocked(t.ID)
	return &cp, nil
}

// pendingCountLocked mirrors the correlated subquery in triggerColumns: fires
// waiting on this trigger, unclaimed only. Callers must hold m.mu.
func (m *mockRepository) pendingCountLocked(triggerID string) int {
	n := 0
	for _, p := range m.pending {
		if p.TriggerID == triggerID && !p.claimed {
			n++
		}
	}
	return n
}

func (m *mockRepository) ListTriggers(_ context.Context, tenantID, agentTypeID string) ([]Trigger, error) {
	if m.listTriggersErr != nil {
		return nil, m.listTriggersErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Trigger
	for _, t := range m.triggers {
		if t.TenantID == tenantID && (agentTypeID == "" || t.AgentTypeID == agentTypeID) {
			cp := *t
			cp.PendingCount = m.pendingCountLocked(t.ID)
			out = append(out, cp)
		}
	}
	return out, nil
}

// ListMatchableTriggersForSource mirrors the SQL: enabled, plus auto-paused, so
// a paused trigger reaches admission and records 'paused' instead of vanishing.
func (m *mockRepository) ListMatchableTriggersForSource(_ context.Context, sourceID string) ([]Trigger, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Trigger
	for _, t := range m.triggers {
		if t.SourceID == sourceID && matchable(t) {
			cp := *t
			cp.PendingCount = m.pendingCountLocked(t.ID)
			out = append(out, cp)
		}
	}
	return out, nil
}

func (m *mockRepository) ListMatchableScheduledTriggers(_ context.Context) ([]Trigger, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Trigger
	for _, t := range m.triggers {
		if t.Kind == KindScheduled && matchable(t) {
			cp := *t
			cp.PendingCount = m.pendingCountLocked(t.ID)
			out = append(out, cp)
		}
	}
	return out, nil
}

func (m *mockRepository) ListMatchableEventTriggers(_ context.Context, tenantID, eventType string) ([]Trigger, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Trigger
	for _, t := range m.triggers {
		if t.Kind == KindEvent && t.TenantID == tenantID && t.EventType == eventType && matchable(t) {
			out = append(out, *t)
		}
	}
	slices.SortFunc(out, func(a, b Trigger) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}

// InTransaction runs fn with no transaction.
func (m *mockRepository) InTransaction(ctx context.Context, fn func(ctx context.Context) error) error {
	return fn(ctx)
}

// InSavepoint runs fn with no savepoint.
func (m *mockRepository) InSavepoint(ctx context.Context, fn func(ctx context.Context) error) error {
	return fn(ctx)
}

// InsertEventDelivery mirrors the unique index on event_id for original deliveries.
func (m *mockRepository) InsertEventDelivery(_ context.Context, d *Delivery) (bool, error) {
	if m.insertDeliveryErr != nil {
		return false, m.insertDeliveryErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if d.RedeliveryOf == nil {
		key := "event|" + d.EventID
		if m.seenDeliv[key] {
			return false, nil
		}
		m.seenDeliv[key] = true
	}
	cp := *d
	m.deliveries = append(m.deliveries, &cp)
	return true, nil
}

func (m *mockRepository) EventCursor(context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.eventCursor, nil
}

func (m *mockRepository) AdvanceEventCursor(_ context.Context, seq int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.eventCursor = max(m.eventCursor, seq)
	return nil
}

// matchable mirrors the SQL predicate `enabled = true OR auto_paused_at IS NOT NULL`.
func matchable(t *Trigger) bool { return t.Enabled || t.AutoPausedAt != nil }

// UpdateTriggerGrant mirrors the conditional UPDATE: it writes only while the
// stored grant is still oldGrantID. beforeGrantUpdate runs first, so a test can
// land a concurrent update in between.
func (m *mockRepository) UpdateTriggerGrant(_ context.Context, t *Trigger, writeEnablement bool, oldGrantID *string) error {
	if m.beforeGrantUpdate != nil {
		m.beforeGrantUpdate()
	}
	m.mu.Lock()
	stored, ok := m.triggers[t.ID]
	if !ok {
		m.mu.Unlock()
		return ErrTriggerNotFound
	}
	if deref(stored.GrantID) != deref(oldGrantID) {
		m.mu.Unlock()
		return ErrTriggerConflict
	}
	defer m.mu.Unlock()
	return m.updateLocked(t, writeEnablement, true, true)
}

func (m *mockRepository) UpdateTrigger(_ context.Context, t *Trigger, writeEnablement, writeRouting bool) error {
	if m.beforeUpdate != nil {
		m.beforeUpdate()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.updateLocked(t, writeEnablement, writeRouting, false)
}

// updateLocked mirrors the SQL: grant_id moves only on the grant-guarded update,
// and the routing rows only when the edit changed routing.
func (m *mockRepository) updateLocked(t *Trigger, writeEnablement, writeRouting, writeGrant bool) error {
	stored, ok := m.triggers[t.ID]
	if !ok {
		return ErrTriggerNotFound
	}
	cp := *t
	if !writeGrant {
		cp.GrantID = stored.GrantID
	}
	if !writeRouting {
		cp.Routing = stored.Routing
	}
	if !writeEnablement {
		// Mirror the SQL: an edit that did not touch enablement leaves the
		// stored enabled/auto_paused_at alone rather than writing back the
		// snapshot the caller read at the start.
		cp.Enabled = stored.Enabled
		cp.AutoPausedAt = stored.AutoPausedAt
	}
	m.triggers[t.ID] = &cp
	return nil
}

func (m *mockRepository) DeleteTrigger(_ context.Context, tenantID, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.triggers[id]
	if !ok || t.TenantID != tenantID {
		return ErrTriggerNotFound
	}
	delete(m.triggers, id)
	return nil
}

func (m *mockRepository) InsertDelivery(_ context.Context, d *Delivery) (bool, error) {
	if m.insertDeliveryErr != nil {
		return false, m.insertDeliveryErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// Mirrors the partial unique index: only ORIGINAL arrivals are deduped. A row
	// naming the delivery it descends from is lineage, and recording it is the
	// entire point of writing it.
	if d.ProviderDeliveryID != "" && d.RedeliveryOf == nil {
		key := d.SourceID + "|" + d.ProviderDeliveryID
		if m.seenDeliv[key] {
			return false, nil
		}
		m.seenDeliv[key] = true
	}
	cp := *d
	if cp.ReceivedAt.IsZero() {
		cp.ReceivedAt = time.Now()
	}
	m.deliveries = append(m.deliveries, &cp)
	return true, nil
}

func (m *mockRepository) SetDeliverySender(_ context.Context, id string, sender DeliverySender) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.deliveries {
		if d.ID == id && d.Sender != nil {
			d.Sender.UserID, d.Sender.Match = sender.UserID, sender.Match
		}
	}
	return nil
}

func (m *mockRepository) UpdateDeliveryOutcome(_ context.Context, id, status string, triggerID, runID, errMsg *string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.deliveries {
		if d.ID == id {
			// Mirrors the SQL: arrival-level statuses survive a later run
			// outcome. What a duplicate IS does not change because a trigger
			// with dedupe off acted on it.
			if d.Status != StatusDuplicate && d.Status != StatusMissed {
				d.Status = status
			}
			d.TriggerID = triggerID
			d.RunID = runID
			d.Error = errMsg
			return nil
		}
	}
	return nil
}

func (m *mockRepository) ListDeliveries(_ context.Context, tenantID string, filter DeliveryFilter) ([]Delivery, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Delivery
	for _, d := range m.deliveries {
		if d.TenantID != tenantID || (filter.SourceID != "" && d.SourceID != filter.SourceID) {
			continue
		}
		if filter.Status != "" && d.Status != filter.Status {
			continue
		}
		if filter.SenderUserID != "" && (d.Sender == nil || d.Sender.UserID != filter.SenderUserID) {
			continue
		}
		if len(filter.TriggerIDs) > 0 && (d.TriggerID == nil || !slices.Contains(filter.TriggerIDs, *d.TriggerID)) {
			continue
		}
		if !filter.ReceivedAfter.IsZero() && d.ReceivedAt.Before(filter.ReceivedAfter) {
			continue
		}
		cp := *d
		if filter.OmitPayload {
			cp.Payload = nil
		}
		out = append(out, cp)
	}
	if limit := max(filter.Limit, 1); len(out) > limit {
		return out[:limit], true, nil
	}
	return out, false, nil
}

// TriggerStats returns the canned stats a test set.
func (m *mockRepository) TriggerStats(_ context.Context, _ string, _ []string, _ time.Time, w StatsWindow) (map[string]TriggerStats, TenantTriggerStats, error) {
	m.statsWindow = w
	return m.triggerStats, m.tenantStats, nil
}

func (m *mockRepository) GetDelivery(_ context.Context, tenantID, id string) (*Delivery, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.deliveries {
		if d.ID == id && d.TenantID == tenantID {
			cp := *d
			return &cp, nil
		}
	}
	return nil, ErrDeliveryNotFound
}

// GetDeliveryByProviderID mirrors the SQL: lineage rows are excluded, so a
// source that has already been replayed still resolves to the one original.
func (m *mockRepository) GetDeliveryByProviderID(_ context.Context, sourceID, providerDeliveryID string) (*Delivery, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.deliveries {
		if d.SourceID == sourceID && d.ProviderDeliveryID == providerDeliveryID && d.RedeliveryOf == nil {
			cp := *d
			return &cp, nil
		}
	}
	return nil, ErrDeliveryNotFound
}

func (m *mockRepository) InsertDeliveryRun(_ context.Context, r *DeliveryRun) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *r
	m.deliveryRuns = append(m.deliveryRuns, &cp)
	return nil
}

// RecordDispatchFailure makes the three writes the Postgres transaction makes.
func (m *mockRepository) RecordDispatchFailure(ctx context.Context, r *DeliveryRun, _ string) error {
	_ = m.InsertDeliveryRun(ctx, r)
	_ = m.UpdateDeliveryOutcome(ctx, r.DeliveryID, StatusFailed, nil, nil, r.Error)
	return m.DeriveDeliveryStatus(ctx, r.DeliveryID)
}

func (m *mockRepository) ListDeliveryRunsForDeliveries(_ context.Context, tenantID string, deliveryIDs []string) (map[string][]DeliveryRun, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	want := map[string]bool{}
	for _, id := range deliveryIDs {
		want[id] = true
	}
	out := map[string][]DeliveryRun{}
	for _, r := range m.deliveryRuns {
		if r.TenantID == tenantID && want[r.DeliveryID] {
			out[r.DeliveryID] = append(out[r.DeliveryID], *r)
		}
	}
	return out, nil
}

func (m *mockRepository) InsertDeliveryKey(_ context.Context, k *DeliveryKey) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *k
	m.deliveryKeys = append(m.deliveryKeys, &cp)
	return nil
}

func (m *mockRepository) ListDeliveryKeysForDeliveries(_ context.Context, tenantID string, deliveryIDs []string) (map[string][]DeliveryKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string][]DeliveryKey{}
	for _, k := range m.deliveryKeys {
		if k.TenantID == tenantID && slices.Contains(deliveryIDs, k.DeliveryID) {
			out[k.DeliveryID] = append(out[k.DeliveryID], *k)
		}
	}
	return out, nil
}

// deliveryRunsFor returns the recorded run rows for a delivery, for assertions.
// outcomeStatuses is what a delivery's fan-out recorded, which is the service's
// output. The delivery's own status is derived from these by SQL, so a service
// test asserts what was recorded and leaves the derivation to
// TestPostgres_DeriveDeliveryStatus.
func (m *mockRepository) outcomeStatuses(deliveryID string) []string {
	var out []string
	for _, r := range m.deliveryRunsFor(deliveryID) {
		out = append(out, r.Status)
	}
	return out
}

func (m *mockRepository) deliveryRunsFor(deliveryID string) []DeliveryRun {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []DeliveryRun
	for _, r := range m.deliveryRuns {
		if r.DeliveryID == deliveryID {
			out = append(out, *r)
		}
	}
	return out
}

// deliveryByID returns the recorded delivery for assertions.
func (m *mockRepository) deliveryByID(id string) *Delivery {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.deliveries {
		if d.ID == id {
			cp := *d
			return &cp
		}
	}
	return nil
}

func (m *mockRepository) lastDelivery() *Delivery {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.deliveries) == 0 {
		return nil
	}
	cp := *m.deliveries[len(m.deliveries)-1]
	return &cp
}

// ── fakeMinter ──────────────────────────────────────────────────────────────

type fakeMinter struct {
	token string
	err   error
	// failFirst makes the first n calls fail with err before calls succeed.
	failFirst int

	mu    sync.Mutex
	calls []mintCall
}

type mintCall struct {
	tenantID    string
	principalID string
}

func (f *fakeMinter) MintServiceToken(_ context.Context, tenantID, principalID, _ string, _ time.Duration) (string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, mintCall{tenantID: tenantID, principalID: principalID})
	n := len(f.calls)
	f.mu.Unlock()
	if f.err != nil && (f.failFirst == 0 || n <= f.failFirst) {
		return "", f.err
	}
	return f.token, nil
}

// callCount returns the number of mints recorded so far.
func (f *fakeMinter) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// reset clears recorded calls so a test can assert on mints made after setup.
func (f *fakeMinter) reset() {
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
}

// ── policy stub server ────────────────────────────────────────────────────────

type policyStub struct {
	server *httptest.Server

	mu         sync.Mutex
	created    map[string]string   // grantID → principalID
	scopes     map[string][]string // grantID → scopes
	lastScopes []string            // scopes of the most recent create
	deleted    []string
	counter    int
	failCreate bool
	// unknownScopes answers a create naming any of them with the policy
	// service's 400 for a scope outside the vocabulary.
	unknownScopes map[string]bool
	// failDelete makes every grant delete answer 500.
	failDelete bool
}

func newPolicyStub() *policyStub {
	ps := &policyStub{created: map[string]string{}, scopes: map[string][]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/policy/grants", func(w http.ResponseWriter, r *http.Request) {
		ps.mu.Lock()
		defer ps.mu.Unlock()
		if ps.failCreate {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req struct {
			PrincipalID string   `json:"principal_id"`
			Scopes      []string `json:"scopes"`
		}
		_ = json.Unmarshal(body, &req)
		for _, sc := range req.Scopes {
			if ps.unknownScopes[sc] {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = fmt.Fprintf(w, `{"code":"invalid_field","message":"scope '%s' is not in the scope vocabulary","details":{"scope":%q}}`, sc, sc)
				return
			}
		}
		ps.counter++
		id := fmt.Sprintf("grant-%d", ps.counter)
		ps.created[id] = req.PrincipalID
		ps.scopes[id] = req.Scopes
		ps.lastScopes = req.Scopes
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(w, `{"id":%q}`, id)
	})
	mux.HandleFunc("GET /api/v1/policy/grants", func(w http.ResponseWriter, r *http.Request) {
		ps.mu.Lock()
		defer ps.mu.Unlock()
		pid := r.URL.Query().Get("principal_id")
		grants := []string{}
		for id, p := range ps.created {
			if p == pid {
				grants = append(grants, fmt.Sprintf(`{"id":%q,"principal_id":%q}`, id, p))
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"grants":[%s]}`, strings.Join(grants, ","))
	})
	mux.HandleFunc("GET /api/v1/policy/grants/{id}", func(w http.ResponseWriter, r *http.Request) {
		ps.mu.Lock()
		defer ps.mu.Unlock()
		id := r.PathValue("id")
		pid, ok := ps.created[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		body, _ := json.Marshal(map[string]any{"id": id, "principal_id": pid, "scopes": ps.scopes[id]})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	})
	mux.HandleFunc("DELETE /api/v1/policy/grants/{id}", func(w http.ResponseWriter, r *http.Request) {
		ps.mu.Lock()
		if ps.failDelete {
			ps.mu.Unlock()
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		ps.deleted = append(ps.deleted, r.PathValue("id"))
		delete(ps.created, r.PathValue("id"))
		ps.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	ps.server = httptest.NewServer(mux)
	return ps
}

func (ps *policyStub) deletedCount() int {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return len(ps.deleted)
}

// ── agents stub server ──────────────────────────────────────────────────────

type startCall struct {
	bearer         string
	agentTypeID    string
	initialMessage string
	// The trigger→run backlink as it went over the wire, so tests assert what
	// kora-agents actually receives rather than what the caller intended.
	triggerID   string
	triggerName string
	triggerKind string
	deliveryID  string
	// The event chain the run was started with.
	causedBy   string
	chainDepth int
	sources    []agentsclient.RunSource
	event      *agentsclient.RunEventSummary
	sender     *agentsclient.RunSender
}

type agentsStub struct {
	server *httptest.Server

	mu         sync.Mutex
	calls      []startCall
	status     int    // run-start response status; 0 → 201
	runErrBody string // run-start error body written when status >= 300
	// statusOnce, when set, applies to the next run-start only and is then
	// cleared: a refusal that resolves on retry, as a young grant does.
	statusOnce int

	// agent-type resolution (GET /api/v1/agent-types/{id}).
	atSlug         string // slug to return; "" → "code-reviewer"
	atTenant       string // tenant to return; "" → testTenant
	atIdentityMode string // identity_mode to return; "" → autonomous-by-default
	atStatus       int    // response status; 0 → 200
	// Caller reads: any bearer other than the minted principal token is a caller asking can_run.
	atNoRun       bool            // answer can_run false to callers
	atNoRunIDs    map[string]bool // answer can_run false to callers for these agent type ids
	callerStatus  int             // response status for caller reads; 0 → atStatus
	callerReads   []string        // agent type ids callers read
	callerBearers []string        // Authorization headers callers sent
	callerDelegs  []string        // delegation headers callers sent

	// atSlugs and atDelegated override the slug and identity of single agent
	// types by id, so a routed trigger can name several distinct candidates.
	atSlugs     map[string]string
	atDelegated map[string]bool

	// agentTypes is what GET /api/v1/agent-types lists.
	agentTypes []agentsclient.AgentType
	// typeQueries records the query of each GET /api/v1/agent-types, and batchStatus
	// fails the ones that carry ids with that status.
	typeQueries []string
	batchStatus int
	// filterByScopes lists only the agent types whose agents:types:<slug>:read
	// scope is in readScopes, as kora-agents does for a caller without
	// agents:types:read.
	filterByScopes bool
	readScopes     []string
	// runs is what GET /api/v1/runs lists, and runsQuery the last query it got.
	runs       []agentsclient.Run
	runsQuery  string
	runsStatus int // non-zero fails the listing with this status
	// messages records POST /api/v1/runs/{id}/messages; messageStatus answers
	// it per run id (0 → 202).
	messages      []messageCall
	messageStatus map[string]int
	// startingRuns answer a message with the 409 of a run that has not started.
	startingRuns map[string]bool
	// terminated records each DELETE /api/v1/runs/{id} as "<run id> <Authorization>".
	terminated []string
}

type messageCall struct {
	bearer, runID, content, triggerID, deliveryID string
	causedBy                                      string
	chainDepth                                    int
	sources                                       []agentsclient.RunSource
	event                                         *agentsclient.RunEventSummary
	sender                                        *agentsclient.RunSender
}

// callerReadIDs returns the agent type ids callers have read, and forgets them.
func (as *agentsStub) callerReadIDs() []string {
	as.mu.Lock()
	defer as.mu.Unlock()
	ids := as.callerReads
	as.callerReads = nil
	return ids
}

func newAgentsStub() *agentsStub {
	as := &agentsStub{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/agent-types/{id}", func(w http.ResponseWriter, r *http.Request) {
		as.mu.Lock()
		status, slug, tenant, identityMode := as.atStatus, as.atSlug, as.atTenant, as.atIdentityMode
		canRun := !as.atNoRun && !as.atNoRunIDs[r.PathValue("id")]
		if auth := r.Header.Get("Authorization"); auth != "Bearer minted-token" {
			as.callerReads = append(as.callerReads, r.PathValue("id"))
			as.callerBearers = append(as.callerBearers, auth)
			as.callerDelegs = append(as.callerDelegs, r.Header.Get("X-Kora-Delegation-Token"))
			if as.callerStatus != 0 {
				status = as.callerStatus
			}
		}
		if s, ok := as.atSlugs[r.PathValue("id")]; ok {
			slug = s
		}
		if as.atDelegated[r.PathValue("id")] {
			identityMode = agentsclient.IdentityModeDelegated
		}
		as.mu.Unlock()
		if status == 0 {
			status = http.StatusOK
		}
		if slug == "" {
			slug = "code-reviewer"
		}
		if tenant == "" {
			tenant = testTenant
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status < 300 {
			fmt.Fprintf(w, `{"id":%q,"tenant_id":%q,"slug":%q,"identity_mode":%q,"can_run":%t}`, r.PathValue("id"), tenant, slug, identityMode, canRun)
		}
	})
	mux.HandleFunc("GET /api/v1/agent-types", func(w http.ResponseWriter, r *http.Request) {
		as.mu.Lock()
		as.typeQueries = append(as.typeQueries, r.URL.RawQuery)
		if r.URL.Query().Has("ids") && as.batchStatus != 0 {
			status := as.batchStatus
			as.mu.Unlock()
			w.WriteHeader(status)
			return
		}
		listed := as.agentTypes
		if r.URL.Query().Has("ids") {
			listed = nil
			for _, at := range as.agentTypes {
				if slices.Contains(strings.Split(r.URL.Query().Get("ids"), ","), at.ID) {
					listed = append(listed, at)
				}
			}
		}
		if as.filterByScopes {
			var readable []agentsclient.AgentType
			for _, at := range listed {
				if slices.Contains(as.readScopes, "agents:types:"+at.Slug+":read") {
					readable = append(readable, at)
				}
			}
			listed = readable
		}
		if r.URL.Query().Get("include") != "effective_access" {
			// Effective connectors come only with the include, as from kora-agents.
			plain := slices.Clone(listed)
			for i := range plain {
				plain[i].EffectiveConnectors = nil
			}
			listed = plain
		}
		body, _ := json.Marshal(map[string]any{"agent_types": listed})
		as.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	})
	mux.HandleFunc("GET /api/v1/runs", func(w http.ResponseWriter, r *http.Request) {
		as.mu.Lock()
		as.runsQuery = r.URL.RawQuery
		body, _ := json.Marshal(map[string]any{"runs": as.runs})
		status := as.runsStatus
		as.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if status != 0 {
			w.WriteHeader(status)
			return
		}
		_, _ = w.Write(body)
	})
	mux.HandleFunc("POST /api/v1/runs/{id}/messages", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Content    string                        `json:"content"`
			TriggerID  string                        `json:"trigger_id"`
			DeliveryID string                        `json:"delivery_id"`
			CausedBy   string                        `json:"caused_by"`
			ChainDepth int                           `json:"chain_depth"`
			Sources    []agentsclient.RunSource      `json:"sources"`
			Event      *agentsclient.RunEventSummary `json:"event"`
			Sender     *agentsclient.RunSender       `json:"sender"`
		}
		_ = json.Unmarshal(body, &req)
		as.mu.Lock()
		as.messages = append(as.messages, messageCall{
			bearer: r.Header.Get("Authorization"), runID: r.PathValue("id"),
			content: req.Content, triggerID: req.TriggerID, deliveryID: req.DeliveryID,
			causedBy: req.CausedBy, chainDepth: req.ChainDepth, sources: req.Sources, event: req.Event, sender: req.Sender,
		})
		status := as.messageStatus[r.PathValue("id")]
		starting := as.startingRuns[r.PathValue("id")]
		as.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case starting:
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"code":"conflict","message":"run is starting","details":{"reason":"run_starting"}}`))
		case status != 0:
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	})
	mux.HandleFunc("DELETE /api/v1/runs/{id}", func(w http.ResponseWriter, r *http.Request) {
		as.mu.Lock()
		as.terminated = append(as.terminated, r.PathValue("id")+" "+r.Header.Get("Authorization"))
		as.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/v1/runs", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			AgentTypeID    string                        `json:"agent_type_id"`
			InitialMessage string                        `json:"initial_message"`
			TriggerID      string                        `json:"trigger_id"`
			TriggerName    string                        `json:"trigger_name"`
			TriggerKind    string                        `json:"trigger_kind"`
			DeliveryID     string                        `json:"delivery_id"`
			CausedBy       string                        `json:"caused_by"`
			ChainDepth     int                           `json:"chain_depth"`
			Sources        []agentsclient.RunSource      `json:"sources"`
			Event          *agentsclient.RunEventSummary `json:"event"`
			Sender         *agentsclient.RunSender       `json:"sender"`
		}
		_ = json.Unmarshal(body, &req)
		as.mu.Lock()
		as.calls = append(as.calls, startCall{
			sender:         req.Sender,
			bearer:         r.Header.Get("Authorization"),
			agentTypeID:    req.AgentTypeID,
			initialMessage: req.InitialMessage,
			triggerID:      req.TriggerID,
			triggerName:    req.TriggerName,
			triggerKind:    req.TriggerKind,
			deliveryID:     req.DeliveryID,
			causedBy:       req.CausedBy,
			chainDepth:     req.ChainDepth,
			sources:        req.Sources,
			event:          req.Event,
		})
		status, errBody := as.status, as.runErrBody
		if as.statusOnce != 0 {
			status, as.statusOnce = as.statusOnce, 0
		}
		as.mu.Unlock()
		if status == 0 {
			status = http.StatusCreated
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status < 300 {
			_, _ = w.Write([]byte(`{"id":"run-1","state":"active"}`))
		} else if errBody != "" {
			_, _ = w.Write([]byte(errBody))
		}
	})
	as.server = httptest.NewServer(mux)
	return as
}

func (as *agentsStub) lastCall() (startCall, bool) {
	as.mu.Lock()
	defer as.mu.Unlock()
	if len(as.calls) == 0 {
		return startCall{}, false
	}
	return as.calls[len(as.calls)-1], true
}

func (as *agentsStub) callCount() int {
	as.mu.Lock()
	defer as.mu.Unlock()
	return len(as.calls)
}

// ── test wiring ─────────────────────────────────────────────────────────────

type testDeps struct {
	repo       *mockRepository
	policy     *policyStub
	agents     *agentsStub
	minter     *fakeMinter
	policyClnt *policyclient.Client
	// The services a test may need alongside the pipeline, sharing this
	// harness's stubs.
	sources  *SourceService
	triggers *TriggerService
	// eval answers the creation-authority checks of routed triggers.
	eval *mockEvaluator
}

// newTestSourceService builds the sources half against the same stubs. It takes
// a sourceStore, so a test that only exercises sources can pass any seven-method
// fake rather than the whole mockRepository.
func newTestSourceService(t *testing.T, repo sourceStore, policy *policyclient.Client, agents agentTypeReader) *SourceService {
	t.Helper()
	cipher, err := newSecretCipher(testCipherKey)
	if err != nil {
		t.Fatalf("newSecretCipher: %v", err)
	}
	return NewSourceService(repo, mustRegistry(), cipher, policy, agents, openTenants{}, "/api/v1/webhooks/", silentLogger())
}

func newTestService(t *testing.T) (*Service, *testDeps) {
	t.Helper()
	repo := newMockRepository()
	cipher, err := newSecretCipher(testCipherKey)
	if err != nil {
		t.Fatalf("newSecretCipher: %v", err)
	}
	ps := newPolicyStub()
	as := newAgentsStub()
	t.Cleanup(func() {
		ps.server.Close()
		as.server.Close()
	})
	pc := policyclient.NewClient(ps.server.URL, func(context.Context) (string, error) { return "system-tok", nil }, silentLogger())
	ac := agentsclient.NewClient(as.server.URL, silentLogger())
	minter := &fakeMinter{token: "minted-token"}
	// nil metrics: instrumentation is injected, and its absence must leave
	// behavior identical. Metrics have their own test.
	admission := NewAdmission(repo, silentLogger())
	svc := NewService(repo, mustRegistry(), cipher, pc, ac, nil, minter, admission, brand.MustNew("kora"), silentLogger(), nil)
	deps := &testDeps{repo: repo, policy: ps, agents: as, minter: minter, policyClnt: pc}
	deps.sources = newTestSourceService(t, repo, pc, ac)
	deps.eval = &mockEvaluator{allow: true}
	deps.triggers = NewTriggerService(repo, mustRegistry(), pc, ac, deps.eval, admission, openTenants{}, silentLogger())
	return svc, deps
}

// InsertScheduledDelivery mirrors the Postgres unique (trigger_id, scheduled_at)
// index, which is the scheduler's concurrency control. It is on the Repository
// interface precisely so this can be faked: the service used to reach the
// concrete Postgres type for it, which made the behaviour untestable.
func (m *mockRepository) InsertScheduledDelivery(_ context.Context, d *Delivery) (bool, error) {
	if m.insertDeliveryErr != nil {
		return false, m.insertDeliveryErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if d.TriggerID != nil && d.ScheduledAt != nil {
		key := "sched|" + *d.TriggerID + "|" + d.ScheduledAt.UTC().Format(time.RFC3339)
		if m.seenDeliv[key] {
			return false, nil
		}
		m.seenDeliv[key] = true
	}
	cp := *d
	if cp.ReceivedAt.IsZero() {
		cp.ReceivedAt = time.Now()
	}
	m.deliveries = append(m.deliveries, &cp)
	return true, nil
}

// DeriveDeliveryStatus records that the service asked for a re-derive.
//
// It does not compute the status. Which outcome wins is a CASE expression, and
// TestPostgres_DeriveDeliveryStatus asserts it against the database; repeating
// the precedence here would only show this file agrees with itself. Counting the
// calls is what a service test needs, because a derive is the signal that an
// asynchronous fan-out has finished.
func (m *mockRepository) DeriveDeliveryStatus(_ context.Context, deliveryID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.derived == nil {
		m.derived = map[string]int{}
	}
	m.derived[deliveryID]++
	return nil
}

// derivedCount is how many times the service re-derived this delivery.
func (m *mockRepository) derivedCount(deliveryID string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.derived[deliveryID]
}

// anyDerived reports whether any delivery has been re-derived, for tests that
// wait on an asynchronous fan-out without knowing the id up front.
func (m *mockRepository) anyDerived() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.derived) > 0
}

func (m *mockRepository) RecordSourceRejection(_ context.Context, sourceID, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if src, ok := m.sources[sourceID]; ok {
		src.RejectionCount++
		now := time.Now()
		src.LastRejectionAt = &now
		src.LastRejectionReason = reason
	}
	return nil
}

func (m *mockRepository) RecordAccepted(_ context.Context, sourceID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if src, ok := m.sources[sourceID]; ok {
		src.AcceptedCount++
	}
	return nil
}

// replayKeyRow is one remembered body fingerprint.
type replayKeyRow struct {
	providerDeliveryID string
	seenAt             time.Time
}

// ClaimReplayKey mirrors the SQL: within the window, the same body is fresh only
// under the delivery id it first arrived with (an ordinary provider retry).
func (m *mockRepository) ClaimReplayKey(_ context.Context, sourceID string, bodyHash []byte, providerDeliveryID string, window time.Duration) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := sourceID + "|" + string(bodyHash)
	seen, ok := m.replayKeys[key]
	if ok && time.Since(seen.seenAt) < window && seen.providerDeliveryID != providerDeliveryID {
		return false, nil
	}
	m.replayKeys[key] = replayKeyRow{providerDeliveryID: providerDeliveryID, seenAt: time.Now()}
	return true, nil
}

func (m *mockRepository) PruneReplayKeys(_ context.Context, window time.Duration) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for k, seen := range m.replayKeys {
		if time.Since(seen.seenAt) >= window {
			delete(m.replayKeys, k)
			n++
		}
	}
	return n, nil
}

func (m *mockRepository) CountRedeliveries(_ context.Context, originalID string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, d := range m.deliveries {
		if d.RedeliveryOf != nil && *d.RedeliveryOf == originalID {
			n++
		}
	}
	return n, nil
}

// allDeliveries returns every persisted delivery. Used to assert that an
// unauthenticated request creates no rows at all.
func (m *mockRepository) allDeliveries() []*Delivery {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*Delivery, len(m.deliveries))
	copy(out, m.deliveries)
	return out
}

// mockEvaluator stands in for the policy evaluator in controller tests.
//
// It embeds the interface so only Check is implemented: anything else the
// triggers package starts calling will panic here rather than silently return a
// zero value, which for an authorization component is the safer failure.
//
// It records the scope it was asked about, because the exact literal is the part
// most likely to be got wrong.
type mockEvaluator struct {
	policy.Evaluator

	allow bool
	err   error
	// deny refuses these scopes even when allow is set.
	deny map[string]bool

	mu       sync.Mutex
	lastArgs policy.CheckInput
}

func (m *mockEvaluator) Check(_ context.Context, in policy.CheckInput) (policy.Result, error) {
	m.mu.Lock()
	m.lastArgs = in
	m.mu.Unlock()
	if m.err != nil {
		return policy.Result{}, m.err
	}
	return policy.Result{Allow: m.allow && !m.deny[scopeOf(in)]}, nil
}

// scopeOf rebuilds the scope literal from a structured check input.
func scopeOf(in policy.CheckInput) string {
	parts := append([]string{in.ResourceType}, in.PathSegments...)
	return strings.Join(append(parts, in.Action), ":")
}

// scopeAsked rebuilds the scope literal from the structured check input.
func (m *mockEvaluator) scopeAsked() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return scopeOf(m.lastArgs)
}

// DueScheduledMinutesWithoutDelivery mirrors the SQL: every minute in the window
// that has no delivery for this trigger.
func (m *mockRepository) DueScheduledMinutesWithoutDelivery(_ context.Context, triggerID string, since time.Time) ([]time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	seen := map[time.Time]bool{}
	for _, d := range m.deliveries {
		if d.TriggerID != nil && *d.TriggerID == triggerID && d.ScheduledAt != nil {
			seen[d.ScheduledAt.UTC().Truncate(time.Minute)] = true
		}
	}

	var out []time.Time
	for t := since.UTC().Truncate(time.Minute); t.Before(time.Now().UTC().Truncate(time.Minute)); t = t.Add(time.Minute) {
		if !seen[t] {
			out = append(out, t)
		}
	}
	return out, nil
}

// ─── Admission control ───────────────────────────────────────────────────────

// pendingRow is the mock's stand-in for a row in trigger_pending_deliveries,
// with the claimed flag the real table keeps as a nullable timestamp.
type pendingRow struct {
	PendingDelivery
	claimed bool
	// claimedAt mirrors the real table's nullable timestamp, which is what the
	// stale-claim reaper acts on: "claimed" alone cannot express "claimed by a
	// worker that died twenty minutes ago".
	claimedAt time.Time
	// dispatchAfter mirrors the coalescing hold; zero means claimable at once.
	dispatchAfter time.Time
}

func (m *mockRepository) EnqueuePending(_ context.Context, p *PendingDelivery) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *p
	if cp.EnqueuedAt.IsZero() {
		cp.EnqueuedAt = time.Now()
	}
	m.pending = append(m.pending, &pendingRow{PendingDelivery: cp})
	return nil
}

// EnqueueWithinCeiling admits unless the test has said the store refuses.
//
// A stub rather than a reimplementation of the occupancy count: what a service
// test has to show is that a refusal is recorded as a dropped outcome, and for
// that the refusal only needs to happen. Whether the real statement refuses at
// the right moment is TestPostgres_EnqueueWithinCeilingRefusesAtTheCeiling's.
func (m *mockRepository) EnqueueWithinCeiling(_ context.Context, p *PendingDelivery, _ int) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.admissionErr != nil {
		return false, m.admissionErr
	}
	if m.refuseAdmission {
		return false, nil
	}
	cp := *p
	if cp.EnqueuedAt.IsZero() {
		cp.EnqueuedAt = time.Now()
	}
	m.pending = append(m.pending, &pendingRow{PendingDelivery: cp})
	return true, nil
}

// ClaimPending hands back the oldest waiting rows, up to limit.
//
// It does not model the ceiling or the enabled check the real statement applies:
// which rows are claimable is decided by SQL, and asserting it here would only
// confirm this file agrees with itself. TestPostgres_StrandedClaimReleasesItsSlot
// and its neighbours cover that against the database.
func (m *mockRepository) ClaimPending(_ context.Context, limit int) ([]PendingDelivery, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var out []PendingDelivery
	for _, p := range m.pending {
		if len(out) >= limit {
			break
		}
		if p.claimed || time.Now().Before(p.dispatchAfter) {
			continue
		}
		p.claimed = true
		p.claimedAt = time.Now()
		out = append(out, p.PendingDelivery)
	}
	return out, nil
}

// ReclaimStalePending mirrors the SQL: un-claim rows whose claim is older than
// the window, returning what was taken back.
func (m *mockRepository) ReclaimStalePending(_ context.Context, olderThan time.Duration) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cutoff := time.Now().Add(-olderThan)
	var out []string
	for _, p := range m.pending {
		if p.claimed && !p.claimedAt.IsZero() && p.claimedAt.Before(cutoff) {
			p.claimed = false
			p.claimedAt = time.Time{}
			out = append(out, p.ID)
		}
	}
	return out, nil
}

func (m *mockRepository) ReleasePending(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pending = slices.DeleteFunc(m.pending, func(p *pendingRow) bool { return p.ID == id })
	return nil
}

// SupersedeAndEnqueue displaces the waiting rows and enqueues the replacement
// under one lock. The mock does both under its own mutex, which is enough for a
// service test to see the newest fire as the only one left; the transactional
// and concurrency guarantees are TestPostgres_SupersedeAndEnqueue's.
func (m *mockRepository) SupersedeAndEnqueue(_ context.Context, p *PendingDelivery) ([]PendingDelivery, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	superseded := m.removePendingLocked(func(row *pendingRow) bool {
		return row.TriggerID == p.TriggerID && !row.claimed
	})
	cp := *p
	if cp.EnqueuedAt.IsZero() {
		cp.EnqueuedAt = time.Now()
	}
	m.pending = append(m.pending, &pendingRow{PendingDelivery: cp})
	return superseded, nil
}

// EnqueueCoalescing mirrors the SQL for a service test: a waiting row with the
// same key and an open window is replaced in place. The row-level concurrency
// guarantees are TestPostgres_EnqueueCoalescing_*'s.
func (m *mockRepository) EnqueueCoalescing(_ context.Context, p *PendingDelivery, window time.Duration) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for _, row := range m.pending {
		if row.TriggerID == p.TriggerID && row.CoalesceKey == p.CoalesceKey && !row.claimed && now.Before(row.dispatchAfter) {
			replaced := row.DeliveryID
			row.DeliveryID, row.Fields, row.EnqueuedAt = p.DeliveryID, p.Fields, now
			return replaced, nil
		}
	}
	cp := *p
	cp.EnqueuedAt = now
	m.pending = append(m.pending, &pendingRow{PendingDelivery: cp, dispatchAfter: now.Add(window)})
	return "", nil
}

// DrainPending mirrors the SQL: only WAITING rows go. A claimed row belongs to a
// live dispatch that will record its own outcome.
func (m *mockRepository) DrainPending(_ context.Context, triggerID string) ([]PendingDelivery, error) {
	return m.removePending(func(p *pendingRow) bool { return p.TriggerID == triggerID && !p.claimed })
}

// DrainOrphanedPending returns whatever the test has staged as orphaned.
//
// Which waiting rows count as orphaned is a query over triggers that no longer
// exist or are switched off, and TestPostgres_DrainOrphanedPending covers it.
// The worker's job, which is what a service test is about, is to record what it
// is handed.
func (m *mockRepository) DrainOrphanedPending(_ context.Context, limit int) ([]OrphanedPending, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.orphaned) > limit {
		out := m.orphaned[:limit]
		m.orphaned = m.orphaned[limit:]
		return out, nil
	}
	out := m.orphaned
	m.orphaned = nil
	return out, nil
}

func (m *mockRepository) TouchPendingClaims(_ context.Context, ids []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.touched = append(m.touched, append([]string(nil), ids...))
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	for _, p := range m.pending {
		if want[p.ID] && p.claimed {
			p.claimedAt = time.Now()
		}
	}
	return nil
}

// touchedBatches returns the id sets passed to TouchPendingClaims, in order, so
// a test can assert the worker re-stamped the rows still waiting behind each
// dispatch.
func (m *mockRepository) touchedBatches() [][]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.touched
}

// TrimPending evicts the oldest rows beyond depth, matching the SQL's OFFSET on
// a newest-first ordering. depth counts the fire about to be enqueued, so the
// offset is depth-1.
func (m *mockRepository) TrimPending(_ context.Context, triggerID string, depth int) ([]PendingDelivery, error) {
	offset := max(depth-1, 0)
	m.mu.Lock()
	var waiting []*pendingRow
	for _, p := range m.pending {
		if p.TriggerID == triggerID && !p.claimed {
			waiting = append(waiting, p)
		}
	}
	slices.SortFunc(waiting, func(a, b *pendingRow) int { return b.EnqueuedAt.Compare(a.EnqueuedAt) })
	evict := map[string]bool{}
	for i, p := range waiting {
		if i >= offset {
			evict[p.ID] = true
		}
	}
	m.mu.Unlock()

	return m.removePending(func(p *pendingRow) bool { return evict[p.ID] })
}

func (m *mockRepository) removePending(match func(*pendingRow) bool) ([]PendingDelivery, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.removePendingLocked(match), nil
}

// removePendingLocked is removePending's body, for callers that already hold
// the mutex (SupersedeAndEnqueue does its delete and insert under one lock).
func (m *mockRepository) removePendingLocked(match func(*pendingRow) bool) []PendingDelivery {
	var removed []PendingDelivery
	kept := m.pending[:0]
	for _, p := range m.pending {
		if match(p) {
			removed = append(removed, p.PendingDelivery)
			continue
		}
		kept = append(kept, p)
	}
	m.pending = kept
	return removed
}

// backdateClaim ages a row's claim, standing in for a worker that claimed it and
// then died: the row the reaper exists to take back.
func (m *mockRepository) backdateClaim(pendingID string, by time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.pending {
		if p.ID == pendingID {
			p.claimedAt = time.Now().Add(-by)
		}
	}
}

func (m *mockRepository) pendingFor(triggerID string) []PendingDelivery {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []PendingDelivery
	for _, p := range m.pending {
		if p.TriggerID == triggerID {
			out = append(out, p.PendingDelivery)
		}
	}
	return out
}

// expireWindows ends every coalescing window a trigger has open, so a test can
// cross the boundary without sleeping.
func (m *mockRepository) expireWindows(triggerID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.pending {
		if p.TriggerID == triggerID && !p.dispatchAfter.IsZero() {
			p.dispatchAfter = time.Now().Add(-time.Second)
		}
	}
}

// ─── Delivery safety ─────────────────────────────────────────────────────────

func (m *mockRepository) BumpConsecutiveFailures(_ context.Context, triggerID string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.triggers[triggerID]
	if !ok {
		return 0, nil
	}
	t.ConsecutiveFailures++
	return t.ConsecutiveFailures, nil
}

func (m *mockRepository) ResetConsecutiveFailures(_ context.Context, triggerID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.triggers[triggerID]; ok {
		t.ConsecutiveFailures = 0
	}
	return nil
}

func (m *mockRepository) AutoPause(_ context.Context, triggerID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.triggers[triggerID]; ok {
		t.Enabled = false
		now := time.Now()
		t.AutoPausedAt = &now
	}
	return nil
}

func (m *mockRepository) GetRetention(_ context.Context, tenantID string) (int, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	days, ok := m.retention[tenantID]
	return days, ok, nil
}

func (m *mockRepository) SetRetention(_ context.Context, tenantID string, days int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.retention[tenantID] = days
	return nil
}

// ObservedEventTypes mirrors the SQL: distinct non-empty event types this source
// has actually delivered, sorted.
func (m *mockRepository) ObservedEventTypes(_ context.Context, sourceID string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	seen := map[string]bool{}
	for _, d := range m.deliveries {
		if d.SourceID == sourceID && d.EventType != "" {
			seen[d.EventType] = true
		}
	}
	out := make([]string, 0, len(seen))
	for et := range seen {
		out = append(out, et)
	}
	slices.Sort(out)
	return out, nil
}

func (m *mockRepository) PendingStats(_ context.Context) (PendingStats, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var stats PendingStats
	for _, t := range m.triggers {
		if t.ConsecutiveFailures > 0 {
			stats.FailingTriggers++
		}
	}
	oldest := time.Time{}
	for _, p := range m.pending {
		if p.claimed {
			stats.Claimed++
			continue
		}
		stats.Waiting++
		if oldest.IsZero() || p.EnqueuedAt.Before(oldest) {
			oldest = p.EnqueuedAt
		}
	}
	if !oldest.IsZero() {
		stats.OldestUnclaimedAge = time.Since(oldest)
	}
	return stats, nil
}

func (m *mockRepository) PurgePayloads(_ context.Context, defaultDays int) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cutoff := time.Now().AddDate(0, 0, -defaultDays)
	var n int64
	for _, d := range m.deliveries {
		if d.Payload != nil && d.ReceivedAt.Before(cutoff) {
			d.Payload = nil
			d.PayloadPurged = true
			n++
		}
	}
	return n, nil
}

// mustRegistry returns one registry shared by every test; building the GitHub
// catalog is slow under -race.
var mustRegistry = sync.OnceValue(func() *Registry {
	r, err := NewRegistry()
	if err != nil {
		panic(err)
	}
	return r
})

// drainPending runs one worker tick synchronously.
//
// Dispatch is asynchronous by design — every fire is queued so it survives a
// restart — so a test that wants to observe the run must drain the queue. This
// keeps those tests end-to-end rather than stopping at "it was queued".
func drainPending(t *testing.T, svc *Service, repo *mockRepository) {
	t.Helper()
	claimed, err := repo.ClaimPending(context.Background(), 64)
	if err != nil {
		t.Fatalf("claim pending: %v", err)
	}
	for _, p := range claimed {
		svc.DispatchPending(context.Background(), p)
		if err := repo.ReleasePending(context.Background(), p.ID); err != nil {
			t.Fatalf("release pending: %v", err)
		}
	}
}

type holdCall struct {
	pendingID, deliveryID, reason string
	delay                         time.Duration
}

// HoldPending records the hold, sets the delivery's reason, and puts a known
// pending row back with its dispatch delayed.
func (m *mockRepository) HoldPending(_ context.Context, pendingID, deliveryID string, delay time.Duration, reason string) error {
	if m.holdErr != nil {
		return m.holdErr
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.holds = append(m.holds, holdCall{pendingID: pendingID, deliveryID: deliveryID, reason: reason, delay: delay})
	for _, p := range m.pending {
		if p.ID == pendingID {
			p.claimed, p.dispatchAfter = false, time.Now().Add(delay)
			p.HoldCount++
		}
	}
	for _, d := range m.deliveries {
		if d.ID == deliveryID {
			d.Reason = &reason
		}
	}
	return nil
}

// ClearDeliveryReason removes a known delivery's reason.
func (m *mockRepository) ClearDeliveryReason(_ context.Context, deliveryID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.deliveries {
		if d.ID == deliveryID {
			d.Reason = nil
		}
	}
	return nil
}

// InsertFeedbackOrigin records the origin.
func (m *mockRepository) InsertFeedbackOrigin(_ context.Context, o *feedbackOrigin) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.origins = append(m.origins, o)
	return nil
}

func (m *mockRepository) RunFeedbackOrigins(context.Context, string, string, string, string) ([]string, error) {
	return nil, nil
}

func (m *mockRepository) FeedbackOriginID(context.Context, string) (string, bool, error) {
	return "", false, nil
}

func (m *mockRepository) UpdateFeedbackState(context.Context, string, func(*integrations.OriginState) (bool, bool)) error {
	return nil
}

func (m *mockRepository) ClaimFeedbackOrigins(context.Context, int, time.Duration) ([]feedbackOrigin, error) {
	return nil, nil
}

func (m *mockRepository) RecordFeedbackWrite(context.Context, feedbackWrite) error { return nil }

func (m *mockRepository) DropFeedbackWrite(context.Context, string) error { return nil }

func (m *mockRepository) SupersedeFeedbackOrigins(context.Context, feedbackOrigin, []string, string) error {
	return nil
}

func (m *mockRepository) FeedbackCursor() EventCursorStore { return m }

func (m *mockRepository) FeedbackOrigin(_ context.Context, tenantID, id string) (*feedbackOrigin, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.feedbackLookupErr != nil {
		return nil, m.feedbackLookupErr
	}
	for _, o := range m.origins {
		if o.TenantID == tenantID && o.Origin.ID == id {
			return o, nil
		}
	}
	return nil, nil
}

func (m *mockRepository) FeedbackSuiteOwned(_ context.Context, tenantID, integration, suite string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.feedbackLookupErr != nil {
		return false, m.feedbackLookupErr
	}
	return slices.ContainsFunc(m.origins, func(o *feedbackOrigin) bool {
		return o.TenantID == tenantID && o.Integration == integration && o.Origin.Created[integrations.CreatedCheckSuite] == suite
	}), nil
}

func (m *mockRepository) RunDispatch(_ context.Context, tenantID, runID string) (string, string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, dr := range m.deliveryRuns {
		if dr.TenantID == tenantID && dr.Status == RunStatusDispatched && dr.RunID != nil && *dr.RunID == runID {
			return dr.DeliveryID, dr.TriggerID, true, nil
		}
	}
	return "", "", false, nil
}

func (m *mockRepository) RecordFeedbackAction(ctx context.Context, a feedbackAction) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	actor := ""
	if claims, ok := token.ClaimsFromContext(ctx); ok {
		actor = claims.Subject
	}
	m.actions, m.actionActors = append(m.actions, a), append(m.actionActors, actor)
	return nil
}
