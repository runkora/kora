package triggers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/runkora/kora/backend/internal/platform/api"
	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
	"github.com/runkora/kora/backend/internal/platform/clients/routescopes"
	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/limits"
	"github.com/runkora/kora/backend/internal/platform/logging"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// maxWebhookBodyBytes caps the inbound webhook body read to defend against
// oversized payloads. GitHub deliveries are well under this.
const maxWebhookBodyBytes = 5 << 20 // 5 MiB

// maxManagementBodyBytes caps every authenticated management body.
//
// The inbound webhook path has always been bounded; the management routes were
// not, and the fire endpoint stores what it is sent — a rejected fire is
// recorded with the values that were rejected, which is what makes it
// diagnosable, and which without a bound lets an authenticated caller write an
// arbitrarily large row per request. A megabyte is orders of magnitude above any
// real trigger definition or set of manual inputs.
const maxManagementBodyBytes = 1 << 20 // 1 MiB

// limitBody bounds what a handler will read before decoding. MaxBytesReader
// makes the read itself fail rather than buffering first, so an oversized body
// costs the limit and not its own size, and api.DecodeJSON turns the failure
// into the ordinary 400.
func limitBody(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxManagementBodyBytes)
}

// Controller wires the Triggers service to HTTP routes. It is a self-contained
// api.Controller mounted by the identity binary alongside the identity controller.
type Controller struct {
	svc      *Service
	sources  *SourceService
	triggers *TriggerService
	authMW   mw.Middleware
	eval     policy.Evaluator
	routes   []routescopes.RouteScope
	basePath string
	logger   logging.Logger
}

// NewController builds the Triggers controller. authMW is the platform JWT auth
// and delegation middleware (supplied by main); eval/routes/basePath drive
// ScopeEnforcementMiddleware on the management routes, exactly as for identity's
// own authenticated routes.
func NewController(svc *Service, sources *SourceService, triggers *TriggerService, authMW mw.Middleware, eval policy.Evaluator, routes []routescopes.RouteScope, basePath string, logger logging.Logger) *Controller {
	return &Controller{svc: svc, sources: sources, triggers: triggers, authMW: authMW, eval: eval, routes: routes, basePath: basePath, logger: logger}
}

// GroupedBy returns "" — routes are registered with paths relative to the
// server base path, like the kora-agents controller.
func (c *Controller) GroupedBy() string { return "" }

// Middleware returns nil; auth is applied per-route so the public webhook
// endpoint can bypass it (mirrors the identity controller).
func (c *Controller) Middleware() mw.MiddlewareHandler { return nil }

// Boot registers the Triggers routes.
//
// Public (unauthenticated, HMAC-verified by the source adapter):
//
//	POST /api/v1/webhooks/{sourceID}          Inbound webhook delivery.
//
// Management (platform-admin; triggers:read / triggers:write). Creating a
// trigger, editing what it runs or when, replaying a delivery, and rotating, enabling
// or disabling a source also need kora-agents to report can_run for the caller
// on each agent involved:
//
//	POST   /api/v1/trigger-sources            Register a webhook source.
//	GET    /api/v1/trigger-sources            List webhook sources.
//	GET    /api/v1/trigger-sources/{id}       Get a webhook source.
//	PATCH  /api/v1/trigger-sources/{id}       Enable/disable, rotate secret or replace a generic source's attribution.
//	DELETE /api/v1/trigger-sources/{id}       Delete a webhook source.
//	POST   /api/v1/triggers                   Create a trigger (any kind).
//	GET    /api/v1/triggers                   List triggers with their stats over ?window=24h|7d (filter ?agent_type_id= ?kind=).
//	GET    /api/v1/triggers/{id}              Get a trigger.
//	PATCH  /api/v1/triggers/{id}              Edit a trigger.
//	DELETE /api/v1/triggers/{id}              Delete a trigger.
//	GET    /api/v1/trigger-deliveries         List deliveries, newest first, keyset-paginated.
//	                                          Filter: ?source_id= ?trigger_id= ?agent_type_id= ?kind= ?status= ?received_after=
//	                                          Page:   ?limit= ?cursor= (echo back next_cursor).
//	GET    /api/v1/trigger-deliveries/{id}    Get a delivery.
//	POST   /api/v1/trigger-deliveries/{id}/redeliver  Replay a delivery.
//	GET    /api/v1/trigger-sources/{id}/event-types   Event catalog for a source.
//	GET    /api/v1/trigger-providers/{provider}/event-types  Event catalog for a provider.
//	GET    /api/v1/trigger-providers/{provider}/fields       Fields for one event type (?event_type=).
//	GET    /api/v1/trigger-retention          Read this tenant's payload retention window.
//	PUT    /api/v1/trigger-retention          Shorten this tenant's payload retention window.
//	POST   /api/v1/triggers/schedule-preview  Preview a schedule's upcoming fires.
//	GET    /api/v1/triggers/routing/candidates  Agent types a routed trigger may name.
//
// Fire (authenticated-only route; the handler requires trigger:fire or
// trigger:{id}:fire because RouteScope cannot express a path-dependent scope):
//
//	POST   /api/v1/trigger-fires/{id}         Fire a manual trigger.
func (c *Controller) Boot(mux *api.Mux) {
	// Public inbound webhook — authenticated by the per-source adapter (HMAC
	// signature for GitHub, bearer token for Alertmanager), not a platform
	// token, so it is registered without the auth chain (like /identity/device).
	mux.Handle("POST /webhooks/{sourceID}", c.handleIngest)

	auth := mw.MiddlewareChain(
		c.authMW,
		mw.ScopeEnforcementMiddleware(c.eval, c.routes, c.basePath, c.logger),
		keepBearer,
	)

	mux.HandleWithMiddleware("POST /trigger-sources", auth, c.handleCreateSource)
	mux.HandleWithMiddleware("GET /trigger-sources", auth, c.handleListSources)
	mux.HandleWithMiddleware("GET /trigger-sources/{id}", auth, c.handleGetSource)
	mux.HandleWithMiddleware("PATCH /trigger-sources/{id}", auth, c.handleUpdateSource)
	mux.HandleWithMiddleware("DELETE /trigger-sources/{id}", auth, c.handleDeleteSource)
	// Reading a source's event catalog is reading the source: it sits under
	// the /trigger-sources prefix and takes triggers:read from the route table.
	mux.HandleWithMiddleware("GET /trigger-sources/{id}/event-types", auth, c.handleSourceEventTypes)
	// Provider catalogs serve the console before a source exists.
	mux.HandleWithMiddleware("GET /trigger-providers/{provider}/event-types", auth, c.handleProviderEventTypes)
	mux.HandleWithMiddleware("GET /trigger-providers/{provider}/fields", auth, c.handleProviderFields)

	mux.HandleWithMiddleware("POST /triggers", auth, c.handleCreateTrigger)
	mux.HandleWithMiddleware("GET /triggers", auth, c.handleListTriggers)
	mux.HandleWithMiddleware("GET /triggers/{id}", auth, c.handleGetTrigger)
	mux.HandleWithMiddleware("PATCH /triggers/{id}", auth, c.handleUpdateTrigger)
	mux.HandleWithMiddleware("DELETE /triggers/{id}", auth, c.handleDeleteTrigger)

	// Fire has its own prefix with an authenticated-only route entry. authorizeFire is the authority.
	mux.HandleWithMiddleware("POST /trigger-fires/{id}", auth, c.handleFireTrigger)

	// Schedule preview for the creation wizard. Read-only and computed from the
	// request alone: it touches no stored trigger and writes nothing.
	//
	// It is a POST because the cron expression and timezone are a body, not a
	// path — and being a POST under the /triggers prefix, the route table gives
	// it triggers:write, not triggers:read. That is stricter than the operation
	// needs and is left as it is deliberately: the callers are the create and
	// edit surfaces, which hold triggers:write already, and a GET variant would
	// be a second route to keep in step for no one who cannot already reach
	// this one.
	mux.HandleWithMiddleware("POST /triggers/schedule-preview", auth, c.handleSchedulePreview)

	// The routing step of the trigger wizard lists agent types with whether the
	// caller may make each a candidate (trigger routing ADR, Console).
	mux.HandleWithMiddleware("GET /triggers/routing/candidates", auth, c.handleRoutingCandidates)

	// The platform event types an event trigger can listen for.
	mux.HandleWithMiddleware("GET /triggers/event-types", auth, c.handleEventTypes)

	mux.HandleWithMiddleware("GET /trigger-deliveries", auth, c.handleListDeliveries)
	mux.HandleWithMiddleware("GET /trigger-deliveries/{id}", auth, c.handleGetDelivery)

	// Replaying a delivery starts real work, so it takes triggers:write like
	// every other route that changes something. The service also requires run
	// authority on every agent the replay would start.
	mux.HandleWithMiddleware("POST /trigger-deliveries/{id}/redeliver", auth, c.handleRedeliver)

	// Payload retention is a tenant-level setting, so it has no id in its path:
	// the tenant comes from the caller's own claims, and a tenant can only ever
	// read or change its own.
	mux.HandleWithMiddleware("GET /trigger-retention", auth, c.handleGetRetention)
	mux.HandleWithMiddleware("PUT /trigger-retention", auth, c.handleSetRetention)
}

// ─── Inbound webhook ──────────────────────────────────────────────────────────

func (c *Controller) handleIngest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sourceID := r.PathValue("sourceID")

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhookBodyBytes))
	if err != nil {
		api.ErrorResponse(ctx, w, c.logger, api.BadRequestError(api.ErrCodeInvalidField, "could not read request body", nil), err)
		return
	}

	result, err := c.svc.Ingest(ctx, sourceID, r.Header, body)
	if err != nil {
		switch {
		// One answer for every way an unauthenticated caller can be refused:
		// "there is nothing here". A distinct 401 for a bad signature told a
		// prober that the source id they guessed is real and that only the
		// secret is missing, which is the one fact this endpoint should never
		// hand out. The reasons stay distinguishable where they belong — the
		// per-reason counter on the source, which the owning tenant can see.
		case errors.Is(err, ErrSignatureInvalid),
			errors.Is(err, ErrMissingDeliveryID),
			errors.Is(err, ErrReplayedPayload),
			errors.Is(err, ErrSourceNotFound),
			errors.Is(err, ErrSourceDisabled):
			api.ErrorResponse(ctx, w, c.logger, api.NotFoundError(api.ErrCodeResourceNotFound, "webhook source not found", nil), nil)
		default:
			api.ErrorResponse(ctx, w, c.logger, api.InternalError(api.ErrCodeInternalError, "failed to process delivery", nil), err)
		}
		return
	}

	switch result.Outcome {
	case IngestHandshake:
		api.JSON(ctx, w, c.logger, http.StatusOK, result.Reply)
	case IngestDuplicate:
		api.JSON(ctx, w, c.logger, http.StatusOK, map[string]string{"status": "duplicate"})
	default:
		api.JSON(ctx, w, c.logger, http.StatusAccepted, map[string]string{"status": "accepted"})
	}
}

// ─── Sources ──────────────────────────────────────────────────────────────────

func (c *Controller) handleCreateSource(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	limitBody(w, r)
	var req CreateSourceRequest
	if !api.DecodeJSON(ctx, r, w, c.logger, &req) {
		return
	}
	resp, err := c.sources.CreateSource(ctx, tenantFromCtx(ctx), req)
	if err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusCreated, resp)
}

func (c *Controller) handleListSources(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sources, err := c.sources.ListSources(ctx, tenantFromCtx(ctx))
	if err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, map[string]any{"sources": sources})
}

func (c *Controller) handleGetSource(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	src, err := c.sources.GetSource(ctx, tenantFromCtx(ctx), r.PathValue("id"))
	if err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, src)
}

func (c *Controller) handleUpdateSource(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	limitBody(w, r)
	var req UpdateSourceRequest
	if !api.DecodeJSON(ctx, r, w, c.logger, &req) {
		return
	}
	resp, err := c.sources.UpdateSource(ctx, tenantFromCtx(ctx), r.PathValue("id"), req)
	if err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, resp)
}

func (c *Controller) handleDeleteSource(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := c.sources.DeleteSource(ctx, tenantFromCtx(ctx), r.PathValue("id")); err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusNoContent, nil)
}

// ─── Triggers ─────────────────────────────────────────────────────────────────

func (c *Controller) handleCreateTrigger(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	limitBody(w, r)
	var req CreateTriggerRequest
	if !api.DecodeJSON(ctx, r, w, c.logger, &req) {
		return
	}
	t, err := c.triggers.CreateTrigger(ctx, tenantFromCtx(ctx), claimsFromCtx(ctx), req)
	if err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusCreated, t)
}

func (c *Controller) handleListTriggers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	window, ok := ParseStatsWindow(q.Get("window"))
	if !ok {
		api.ErrorResponse(ctx, w, c.logger,
			api.BadRequestError(api.ErrCodeInvalidField, "window must be 24h or 7d", map[string]any{"field": "window"}), nil)
		return
	}
	triggers, stats, err := c.triggers.ListTriggersWithStats(ctx, tenantFromCtx(ctx), q.Get("agent_type_id"), q.Get("kind"), window)
	if err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	for i := range triggers {
		c.setCanFire(ctx, &triggers[i])
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, map[string]any{"triggers": triggers, "stats": stats})
}

// setCanFire records whether the caller passes authorizeFire for t. Any refusal
// or evaluator error reads as false.
func (c *Controller) setCanFire(ctx context.Context, t *Trigger) {
	t.CanFire = c.authorizeFire(ctx, t.ID) == nil
}

func (c *Controller) handleGetTrigger(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := c.triggers.GetTrigger(ctx, tenantFromCtx(ctx), r.PathValue("id"))
	if err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	c.setCanFire(ctx, t)
	api.JSON(ctx, w, c.logger, http.StatusOK, t)
}

func (c *Controller) handleUpdateTrigger(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	limitBody(w, r)
	var req UpdateTriggerRequest
	if !api.DecodeJSON(ctx, r, w, c.logger, &req) {
		return
	}
	t, err := c.triggers.UpdateTrigger(ctx, tenantFromCtx(ctx), r.PathValue("id"), claimsFromCtx(ctx), req)
	if err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, t)
}

func (c *Controller) handleDeleteTrigger(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := c.triggers.DeleteTrigger(ctx, tenantFromCtx(ctx), r.PathValue("id")); err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusNoContent, nil)
}

// handleFireTrigger handles POST /api/v1/trigger-fires/{id}.
//
// Firing is authorized per trigger, here rather than on the route.
// ScopeEnforcementMiddleware matches static path prefixes, so it cannot express
// a scope containing the trigger id. The route entry is authenticated-only, so
// triggers:write neither grants nor is needed for a fire.
//
// The caller's permission does not narrow what the run can do. The run executes
// under the trigger's own principal, so a caller with narrow permissions firing
// a broadly-scoped trigger gets the trigger's scope. That is deliberate — a
// manual trigger is a published capability with a fixed blast radius — and it is
// exactly why firing needs its own check (ADR Decision 6).
func (c *Controller) handleFireTrigger(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	triggerID := r.PathValue("id")

	if err := c.authorizeFire(ctx, triggerID); err != nil {
		c.logger.Warn(ctx, "fire refused: caller lacks the per-trigger fire scope",
			logging.Field{Key: "trigger_id", Value: triggerID},
			logging.Field{Key: "error", Value: err.Error()},
		)
		api.ErrorResponse(ctx, w, c.logger,
			api.ForbiddenError(api.ErrCodeForbidden, "not authorized to fire this trigger", nil), err)
		return
	}

	limitBody(w, r)
	var req FireTriggerRequest
	if !api.DecodeJSON(ctx, r, w, c.logger, &req) {
		return
	}
	callerID := principalFromCtx(ctx)
	resp, err := c.svc.FireTrigger(ctx, tenantFromCtx(ctx), triggerID, callerID, req)
	if err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusAccepted, resp)
}

// authorizeFire checks the caller holds trigger:<id>:fire, failing closed.
//
// The scope puts the identifier before the action, following the platform's
// qualified-scope convention: hierarchy is by prefix, so a grant on "trigger"
// covers every trigger and "trigger:<id>" covers every action on one. The
// inverted form (triggers:fire:<id>) would make "triggers:fire" fail to cover a
// specific trigger, turning the hierarchy upside down. No wildcard literal is
// introduced.
func (c *Controller) authorizeFire(ctx context.Context, triggerID string) error {
	claims, ok := token.ClaimsFromContext(ctx)
	if !ok || claims == nil {
		return ErrFireForbidden
	}
	if c.eval == nil {
		// Misconfiguration, not a permission decision. Refuse rather than
		// treat an absent evaluator as an allow.
		return fmt.Errorf("%w: no policy evaluator configured", ErrFireForbidden)
	}

	result, err := c.eval.Check(ctx, policy.CheckInput{
		Claims:       claims,
		Delegation:   policy.DelegationFromContext(ctx),
		ResourceType: "trigger",
		PathSegments: []string{triggerID},
		Action:       "fire",
	})
	if err != nil {
		// Fail closed: an evaluator error must not become an allow.
		return fmt.Errorf("evaluate fire scope: %w", err)
	}
	if !result.Allow {
		return fmt.Errorf("%w: trigger:%s:fire", ErrFireForbidden, triggerID)
	}
	return nil
}

func (c *Controller) handleEventTypes(w http.ResponseWriter, r *http.Request) {
	api.JSON(r.Context(), w, c.logger, http.StatusOK, EventCatalogResponse{EventTypes: events.Types()})
}

// handleRoutingCandidates lists the agent types the caller may read, with
// runnable from the caller's can_run on each. The caller's own token reads
// them, so the list is what the caller may see.
func (c *Controller) handleRoutingCandidates(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	candidates, err := c.triggers.RoutingCandidates(ctx)
	if err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, map[string]any{"agent_types": candidates})
}

// ─── Deliveries ───────────────────────────────────────────────────────────────

// listDeliveriesResponse is GET /trigger-deliveries: one page, newest first.
// NextCursor is absent on the last page.
type listDeliveriesResponse struct {
	Deliveries []Delivery `json:"deliveries"`
	NextCursor string     `json:"next_cursor,omitempty"`
}

func (c *Controller) handleListDeliveries(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	// A removed parameter is refused so a caller still sending it does not take
	// an unbounded page for the window it asked for.
	if q.Has("received_before") {
		api.ErrorResponse(ctx, w, c.logger,
			api.BadRequestError(api.ErrCodeInvalidField, "received_before was removed; page with cursor", map[string]any{"field": "received_before"}), nil)
		return
	}
	cursor, err := parseDeliveryCursor(q.Get("cursor"))
	if err != nil {
		api.ErrorResponse(ctx, w, c.logger,
			api.BadRequestError(api.ErrCodeInvalidField, "cursor is not a value this API issued", map[string]any{"field": "cursor"}), err)
		return
	}
	triggerIDs, err := c.deliveryScope(ctx, q.Get("trigger_id"), q.Get("agent_type_id"))
	if err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	if triggerIDs != nil && len(triggerIDs) == 0 {
		api.JSON(ctx, w, c.logger, http.StatusOK, listDeliveriesResponse{Deliveries: []Delivery{}})
		return
	}
	senderUser, err := deliverySenderUser(ctx, q.Get("sender_user"))
	if err != nil {
		api.ErrorResponse(ctx, w, c.logger,
			api.BadRequestError(api.ErrCodeInvalidField, err.Error(), map[string]any{"field": "sender_user"}), nil)
		return
	}
	if senderUser == "" && q.Get("sender_user") != "" {
		// me with no subject matches no sender, as on the runs list.
		api.JSON(ctx, w, c.logger, http.StatusOK, listDeliveriesResponse{Deliveries: []Delivery{}})
		return
	}
	filter := DeliveryFilter{
		SourceID:     q.Get("source_id"),
		TriggerIDs:   triggerIDs,
		Kind:         q.Get("kind"),
		SenderUserID: senderUser,
		OmitPayload:  q.Get("omit_payload") == "true",
		Status:       q.Get("status"),
		Limit:        limit,
		Cursor:       cursor,
	}
	if raw := q.Get("received_after"); raw != "" {
		after, parseErr := time.Parse(time.RFC3339, raw)
		if parseErr != nil {
			apiErr := api.BadRequestError(api.ErrCodeInvalidField, "received_after must be an RFC 3339 timestamp", map[string]any{"field": "received_after"})
			api.ErrorResponse(ctx, w, c.logger, apiErr, parseErr)
			return
		}
		filter.ReceivedAfter = after
	}
	deliveries, nextCursor, err := c.svc.ListDeliveries(ctx, tenantFromCtx(ctx), filter)
	if err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	if !c.canReadEvents(ctx) {
		withoutEvents(deliveries)
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, listDeliveriesResponse{Deliveries: deliveries, NextCursor: nextCursor})
}

// errSenderUserInvalid refuses a sender_user that is neither me nor a user id.
var errSenderUserInvalid = fmt.Errorf("sender_user must be me or a user id of at most %d characters", agentsclient.MaxRunSenderFieldRunes)

// deliverySenderUser is the person the sender_user filter names: the caller for
// me, else the id given. It is "" for me when the caller has no subject.
func deliverySenderUser(ctx context.Context, raw string) (string, error) {
	if utf8.RuneCountInString(raw) > agentsclient.MaxRunSenderFieldRunes {
		return "", errSenderUserInvalid
	}
	if raw != "me" {
		return raw, nil
	}
	if claims, ok := token.ClaimsFromContext(ctx); ok && claims != nil {
		return claims.Subject, nil
	}
	return "", nil
}

// handleGetDelivery returns one delivery, redacted like a listing for a caller without events:read.
func (c *Controller) handleGetDelivery(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	d, err := c.svc.GetDelivery(ctx, tenantFromCtx(ctx), r.PathValue("id"))
	if err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	one := []Delivery{*d}
	if !c.canReadEvents(ctx) {
		withoutEvents(one)
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, one[0])
}

// canReadEvents reports whether the caller holds events:read. An evaluator error reads as false.
func (c *Controller) canReadEvents(ctx context.Context) bool {
	claims, _ := token.ClaimsFromContext(ctx)
	missing, err := missingScopes(ctx, c.eval, claims, eventsReadScopes)
	if err != nil {
		c.logger.Warn(ctx, "events:read check failed", logging.Field{Key: "error", Value: err.Error()})
		return false
	}
	return len(missing) == 0
}

// withoutEvents drops from event deliveries every field that can carry event
// content: the stored event, rendered keys and upstream error text. Redelivery
// still reads the stored event.
func withoutEvents(deliveries []Delivery) {
	for i := range deliveries {
		d := &deliveries[i]
		if d.Kind != KindEvent {
			continue
		}
		d.Payload, d.PayloadExcerpt, d.CoalesceKeys, d.Error = nil, "", nil, nil
		for j := range d.Runs {
			run := &d.Runs[j]
			// A failed or denied start carries the upstream error. Other reasons are the platform's own.
			if run.Status == RunStatusFailed || run.Status == RunStatusDenied {
				run.Error = nil
			}
			if run.Routing != nil {
				routing := *run.Routing
				routing.JoinKey, routing.Error = nil, nil
				run.Routing = &routing
			}
		}
	}
}

// deliveryScope resolves ?trigger_id= or ?agent_type_id= to the triggers whose
// deliveries to list: nil for the whole tenant, empty for an agent with no triggers.
func (c *Controller) deliveryScope(ctx context.Context, triggerID, agentTypeID string) ([]string, error) {
	switch {
	case triggerID != "" && agentTypeID != "":
		return nil, fmt.Errorf("%w: use one of trigger_id and agent_type_id", ErrValidation)
	case triggerID != "":
		return []string{triggerID}, nil
	case agentTypeID == "":
		return nil, nil
	}
	triggers, err := c.triggers.ListTriggers(ctx, tenantFromCtx(ctx), agentTypeID, "")
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(triggers))
	for i := range triggers {
		ids[i] = triggers[i].ID
	}
	return ids, nil
}

// handleRedeliver handles POST /api/v1/trigger-deliveries/{id}/redeliver.
//
// 202 with the NEW delivery id: a replay is a new arrival that names the one it
// replays, and the caller follows the new id to see what it did. The original is
// never touched.
func (c *Controller) handleRedeliver(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	resp, err := c.svc.Redeliver(ctx, tenantFromCtx(ctx), r.PathValue("id"), principalFromCtx(ctx), c.canReadEvents(ctx))
	if err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusAccepted, resp)
}

// ─── Event catalog ──────────────────────────────────────────────────────────

func (c *Controller) handleSourceEventTypes(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	resp, err := c.sources.SourceEventTypes(ctx, tenantFromCtx(ctx), r.PathValue("id"))
	if err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, resp)
}

func (c *Controller) handleProviderEventTypes(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	resp, err := c.sources.ProviderEventTypes(r.PathValue("provider"))
	if err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, resp)
}

func (c *Controller) handleProviderFields(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	resp, err := c.sources.ProviderFields(r.PathValue("provider"), r.URL.Query().Get("event_type"))
	if err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, resp)
}

// ─── Payload retention ────────────────────────────────────────────────────────

func (c *Controller) handleGetRetention(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	resp, err := c.svc.GetRetention(ctx, tenantFromCtx(ctx))
	if err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, resp)
}

// handleSetRetention replaces the whole setting, which is why it is a PUT: there
// is one field, and a partial update of one field is the same request.
func (c *Controller) handleSetRetention(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	limitBody(w, r)
	var req UpdateRetentionRequest
	if !api.DecodeJSON(ctx, r, w, c.logger, &req) {
		return
	}
	resp, err := c.svc.SetRetention(ctx, tenantFromCtx(ctx), req)
	if err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, resp)
}

// ─── helpers ──────────────────────────────────────────────────────────────────

// writeRefusal answers a write refused because the item or tenant is managed in git, or because a
// tenant limit is reached. It reports whether it wrote a response.
func (c *Controller) writeRefusal(ctx context.Context, w http.ResponseWriter, err error) bool {
	var exceeded *limits.ExceededError
	if errors.As(err, &exceeded) {
		limits.Write(ctx, w, c.logger, exceeded)
		return true
	}
	return declarative.WriteRefusal(ctx, w, c.logger, err)
}

func (c *Controller) writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	ctx := r.Context()
	var ive *InputValidationError
	var mse *MissingScopesError
	var gre *GrantRevokeError
	if c.writeRefusal(ctx, w, err) {
		return
	}
	switch {
	case errors.As(err, &mse):
		// 403 with the scopes, so the caller knows what to ask for.
		api.ErrorResponse(ctx, w, c.logger, api.ForbiddenError(api.ErrCodeForbidden, err.Error(),
			map[string]any{"missing_scopes": mse.Scopes}), nil)
	case errors.Is(err, ErrSourceNotFound), errors.Is(err, ErrTriggerNotFound), errors.Is(err, ErrDeliveryNotFound),
		errors.Is(err, ErrProviderNotFound):
		api.ErrorResponse(ctx, w, c.logger, api.NotFoundError(api.ErrCodeResourceNotFound, err.Error(), nil), nil)
	case errors.Is(err, ErrTriggerAtCapacity):
		// 429 rather than 500: the trigger is healthy, it is just busy, and the
		// caller should retry rather than treat this as a fault.
		api.ErrorResponse(ctx, w, c.logger, api.TooManyRequestsError(api.ErrCodeTooManyRequests, err.Error(), nil), nil)
	case errors.Is(err, ErrTriggerConflict):
		api.ErrorResponse(ctx, w, c.logger, api.ConflictError(api.ErrCodeConflict, err.Error(), nil), nil)
	case errors.As(err, &gre):
		// The update is stored. Grant ids stay in the log.
		api.ErrorResponse(ctx, w, c.logger, api.InternalError(api.ErrCodeInternalError,
			"trigger updated, but its previous grant could not be revoked and is still live; ask your platform team to revoke it",
			map[string]any{"trigger_id": gre.TriggerID}), err)
	case errors.Is(err, ErrTriggerDisabled), errors.Is(err, ErrTriggerAutoPaused):
		// 409 for both: the trigger is not accepting fires until someone acts.
		// Which one it is decides what that action is, so the two keep separate
		// messages rather than one "disabled". The code is 'conflict', not
		// 'resource_already_exists' — nothing was being created, and a client
		// branching on the code was being told the opposite of what happened.
		api.ErrorResponse(ctx, w, c.logger, api.ConflictError(api.ErrCodeConflict, err.Error(), nil), nil)
	case errors.Is(err, ErrSourceNameTaken), errors.Is(err, ErrDeclaredNameTaken), errors.Is(err, ErrAPINameTaken):
		api.ErrorResponse(ctx, w, c.logger, api.ConflictError(api.ErrCodeResourceExists, err.Error(), nil), nil)
	case errors.Is(err, ErrNotRedeliverable):
		// 400: the delivery exists and the caller may see it, but replaying this
		// one is not a thing that can be done. The message says which reason.
		api.ErrorResponse(ctx, w, c.logger, api.ValidationError(api.ErrCodeValidationFailed, err.Error(), nil), nil)
	case errors.Is(err, ErrBindForbidden):
		api.ErrorResponse(ctx, w, c.logger, api.ForbiddenError(api.ErrCodeForbidden, err.Error(), nil), nil)
	case errors.Is(err, ErrWrongKind):
		api.ErrorResponse(ctx, w, c.logger, api.BadRequestError(api.ErrCodeInvalidField, err.Error(), nil), nil)
	case errors.As(err, &ive):
		// Per-field detail so the console can mark the offending inputs rather
		// than showing one opaque message.
		details := make(map[string]any, len(ive.Problems))
		for k, v := range ive.Problems {
			details[k] = v
		}
		api.ErrorResponse(ctx, w, c.logger,
			api.ValidationError(api.ErrCodeValidationFailed, "one or more inputs are invalid", details), nil)
	case errors.Is(err, ErrValidation), errors.Is(err, ErrUnknownProvider):
		api.ErrorResponse(ctx, w, c.logger, api.ValidationError(api.ErrCodeValidationFailed, err.Error(), nil), nil)
	default:
		api.ErrorResponse(ctx, w, c.logger, api.InternalError(api.ErrCodeInternalError, "request failed", nil), err)
	}
}

type bearerKey struct{}

// keepBearer stores the caller's bearer and any delegation the auth chain
// verified, so the service can ask kora-agents about the caller's own access.
var keepBearer = mw.NewMiddleware(func(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		caller := agentsclient.Caller{
			Bearer:     strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")),
			Delegation: strings.TrimSpace(r.Header.Get(mw.DelegationTokenHeader)),
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), bearerKey{}, caller)))
	})
})

// callerOf returns the caller keepBearer stored, or the zero Caller outside a management request.
func callerOf(ctx context.Context) agentsclient.Caller {
	c, _ := ctx.Value(bearerKey{}).(agentsclient.Caller)
	return c
}

func tenantFromCtx(ctx context.Context) string {
	claims, ok := token.ClaimsFromContext(ctx)
	if !ok || claims == nil {
		return ""
	}
	return claims.Kora.TenantID
}

// claimsFromCtx returns the caller's verified claims, or nil.
func claimsFromCtx(ctx context.Context) *token.PlatformClaims {
	claims, _ := token.ClaimsFromContext(ctx)
	return claims
}

func principalFromCtx(ctx context.Context) string {
	claims, ok := token.ClaimsFromContext(ctx)
	if !ok || claims == nil {
		return ""
	}
	return claims.Subject
}

// handleSchedulePreview answers "what will this actually do?" before a schedule
// is saved.
//
// A cron expression is easy to get subtly wrong, and the failure mode is a
// trigger that looks healthy and quietly never runs. Showing the next few fires
// in the schedule's own timezone turns that into something an admin can catch
// while creating it.
func (c *Controller) handleSchedulePreview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	limitBody(w, r)
	var req SchedulePreviewRequest
	if !api.DecodeJSON(ctx, r, w, c.logger, &req) {
		return
	}
	preview, err := c.svc.SchedulePreview(req)
	if err != nil {
		c.writeServiceError(w, r, err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, preview)
}
