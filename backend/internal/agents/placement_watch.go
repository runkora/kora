package agents

import (
	"context"
	"encoding/json"
	"time"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// placementPollInterval is how often the watcher compares the registry with
// what it last saw. The registry re-reads its file only when the file's
// modification time or size changes, so a pass over an unchanged file is cheap.
const placementPollInterval = 30 * time.Second

// placementApplier re-renders one agent's resources, the pool among them, and
// reconciles the pool of a tenant that has no active agent.
type placementApplier interface {
	ProvisionAgentType(ctx context.Context, at AgentType, namespace string) error
	ApplyTenantPool(ctx context.Context, tenantID, namespace string) error
}

// placementRegistry is the part of the kora-tenants registry the watcher reads.
type placementRegistry interface {
	TenantIDs() []string
	TenantPlacement(tenantID string) (declarative.Placement, bool)
}

// PlacementWatcher re-renders the agents of a tenant whose placement changed
// in the kora-tenants registry. The pool Deployment of that tenant gets the new
// node selector, tolerations and replicas. A changed selector or toleration
// changes the pool pod template hash, which rolls the tenant's pool pods and,
// through the scaler, its bound agent pods (docs/adr/2026-11-22-agent-cold-tier.md).
// A new sandbox pod reads the placement when it is built, so it needs no re-render.
// See docs/adr/2026-12-07-tenant-limits-placement-and-usage.md, Decision 8.
type PlacementWatcher struct {
	registry placementRegistry
	lister   activeAgentTypeLister
	applier  placementApplier
	// namespaceFn maps a tenant ID to its namespace.
	namespaceFn func(tenantID string) string
	logger      logging.Logger
	interval    time.Duration
	// seen holds the encoded placement last applied for each tenant.
	seen map[string]string
	// started is set once the first pass has run.
	started bool
}

// NewPlacementWatcher returns a watcher over registry. Its first pass applies
// every tenant that declares a placement. ApplyAll only logs a failure and does
// not retry, so a placement that changed while the service was down would
// otherwise stay unapplied. A tenant with no placement is left to ApplyAll,
// which renders every agent at startup.
func NewPlacementWatcher(registry placementRegistry, lister activeAgentTypeLister, applier placementApplier, namespaceFn func(string) string, logger logging.Logger) *PlacementWatcher {
	return &PlacementWatcher{
		registry: registry, lister: lister, applier: applier, namespaceFn: namespaceFn,
		logger: logger, interval: placementPollInterval, seen: map[string]string{},
	}
}

// Start runs until ctx ends.
func (w *PlacementWatcher) Start(ctx context.Context) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		w.Sync(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Sync compares each tenant's placement with the one last seen and re-renders
// the agents of every tenant that changed. A tenant seen for the first time is
// re-rendered too: that covers the registry at startup, where only a tenant
// that declares a placement needs it, and a tenant that was suspended and is
// active again may have changed its placement while it was gone. A tenant whose re-render fails is forgotten, so the next
// pass tries again. A tenant with no active agent still has a pool, so its pool
// is reconciled directly.
func (w *PlacementWatcher) Sync(ctx context.Context) {
	ids := w.registry.TenantIDs()
	current := make(map[string]string, len(ids))
	var changed []string
	for _, id := range ids {
		placement, declared := w.registry.TenantPlacement(id)
		encoded, err := json.Marshal(placement)
		if err != nil {
			w.logger.Warn(ctx, "encode tenant placement failed",
				logging.Field{Key: "tenant_id", Value: id}, logging.Field{Key: "error", Value: err.Error()})
			continue
		}
		current[id] = string(encoded)
		prev, known := w.seen[id]
		if known && prev != current[id] || !known && (w.started || declared) {
			changed = append(changed, id)
		}
	}
	w.started = true
	// A tenant gone from the registry is forgotten, so one that returns is recorded afresh.
	w.seen = current
	if len(changed) == 0 {
		return
	}
	ats, err := w.lister.ListActiveAgentTypes(ctx)
	if err != nil {
		w.logger.Error(ctx, "list agent types to re-render placement failed", logging.Field{Key: "error", Value: err.Error()})
		w.retryLater(changed)
		return
	}
	for _, id := range changed {
		if !w.reapply(ctx, id, ats) {
			w.retryLater([]string{id})
		}
	}
}

// reapply re-renders every agent of the tenant and reports whether all succeeded.
// The pool is per tenant, so after the first agent the others find it unchanged.
func (w *PlacementWatcher) reapply(ctx context.Context, tenantID string, ats []AgentType) bool {
	ok := true
	agents := 0
	for _, at := range ats {
		if at.TenantID != tenantID {
			continue
		}
		agents++
		if err := w.applier.ProvisionAgentType(ctx, at, w.namespaceFn(tenantID)); err != nil {
			ok = false
			w.logger.Warn(ctx, "re-render agent for tenant placement failed",
				logging.Field{Key: "tenant_id", Value: tenantID},
				logging.Field{Key: "slug", Value: at.Slug},
				logging.Field{Key: "error", Value: err.Error()})
		}
	}
	if agents == 0 {
		// The pool outlives the tenant's last agent and the scaler skips a tenant with none.
		if err := w.applier.ApplyTenantPool(ctx, tenantID, w.namespaceFn(tenantID)); err != nil {
			ok = false
			w.logger.Warn(ctx, "reconcile tenant pool for placement failed",
				logging.Field{Key: "tenant_id", Value: tenantID}, logging.Field{Key: "error", Value: err.Error()})
		}
	}
	return ok
}

// retryLater forgets each tenant, so the next pass reads it as seen for the first time and
// re-renders it again.
func (w *PlacementWatcher) retryLater(tenantIDs []string) {
	for _, id := range tenantIDs {
		delete(w.seen, id)
	}
}
