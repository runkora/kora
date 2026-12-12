package inferencegw

import (
	"context"
	"errors"
	"fmt"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/clients/routescopes"
	"github.com/runkora/kora/backend/internal/platform/limits"
	"github.com/runkora/kora/backend/internal/platform/logging"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// Controller wires the inference gateway service to HTTP routes.
// Handler implementations are split by dialect:
//
//   - handlers_openai.go      — OpenAI-compatible dialect (POST /chat/completions, GET /models)
//   - handlers_anthropic.go   — Anthropic Messages dialect (POST /messages)
//   - handlers_embeddings.go  — OpenAI Embeddings API (POST /embeddings)
//   - handlers_systemone.go   — System One decision API (POST /systemone)
//   - handlers_responses.go   — OpenAI Responses API (POST /responses)
type Controller struct {
	svc       *Service
	verifier  *token.Verifier
	eval      policy.Evaluator
	routes    []routescopes.RouteScope
	basePath  string
	blocklist mw.JTIBlocklist
	runs      runReader
	logger    logging.Logger
}

// NewController constructs a ready-to-boot inference gateway Controller.
// JWT verification config is loaded from the environment via token.LoadConfig —
// callers do not need to construct or inject a Verifier.
//
// routes and eval are passed to ScopeEnforcementMiddleware for in-process
// route → scope enforcement (docs/adr/2026-06-04-platform-scope-enforcement-middleware.md). basePath must match the server's
// BasePath so the middleware can reconstruct absolute paths after
// http.StripPrefix removes the prefix.
//
// blocklist is the shared revoked-JTI set (storage.NewJTIBlocklist) used to
// reject revoked delegation tokens before natural expiry
// (docs/adr/2026-07-23-delegated-agent-identity.md). May be nil in tests.
func NewController(ctx context.Context, svc *Service, eval policy.Evaluator, routes []routescopes.RouteScope, basePath string, blocklist mw.JTIBlocklist, runs runReader, logger logging.Logger) *Controller {
	verifier := token.NewVerifierFromConfig(ctx, token.LoadConfig())
	return &Controller{svc: svc, verifier: verifier, eval: eval, routes: routes, basePath: basePath, blocklist: blocklist, runs: runs, logger: logger}
}

// runReader asks kora-agents whether the caller may read a run. Run spend is
// as private as the run, so the run usage meter applies the same rule.
type runReader interface {
	CanReadRun(ctx context.Context, bearer, delegation, runID string) error
}

// GroupedBy returns the route prefix. The inference gateway mounts directly
// under the server base path — routes like /chat/completions, /messages, /models
// are composed with the server's basePath (/v1) by the API layer.
func (c *Controller) GroupedBy() string { return "" }

// Middleware returns the controller-level middleware chain applied to every
// route registered in Boot. AuthMiddleware verifies the platform JWT and stores
// the claims in context — no handler needs to touch auth directly.
//
// Execution order:
//
//	xAPIKeyMiddleware                 — promotes x-api-key to Authorization: Bearer
//	koraCredentialMiddleware           — strips kora_ prefix from bearer value
//	AuthMiddleware                    — verifies JWT, stores claims in context
//	DelegationMiddlewareWithBlocklist — extracts X-Kora-Delegation-Token, stores in context
func (c *Controller) Middleware() mw.MiddlewareHandler {
	return mw.MiddlewareChain(
		xAPIKeyMiddleware(),
		koraCredentialMiddleware(),
		mw.AuthMiddleware(c.verifier, c.logger),
		mw.DelegationMiddlewareWithBlocklist(c.logger, c.verifier, c.blocklist),
		mw.ScopeEnforcementMiddleware(c.eval, c.routes, c.basePath, c.logger),
	)
}

// Boot registers all inference gateway routes with the Mux.
//
// Route map:
//
//	POST   /chat/completions      OpenAI-dialect completions (streaming and non-streaming)
//	POST   /messages              Anthropic Messages API dialect
//	POST   /embeddings            OpenAI Embeddings API
//	POST   /responses             OpenAI Responses API (streaming and non-streaming)
//	POST   /systemone             System One decision API (typed questions, probabilities)
//	GET    /models                List the models the caller can use
//	GET    /usage/stats           Per-PAT usage aggregates (request count, last used)
//	GET    /usage/budget          Caller's current budget status (spend, limit, has_limit)
//	GET    /usage/run/{runID}      Per-run spend + token total (run chat usage meter)
//	GET    /usage/agent-type/{slug}  One agent's insights, the agent-insights shape for one slug (?period=24h|7d|30d|90d, default 7d)
//	GET    /usage/agent-insights  Agent usage, model split, trend, previous total and budgets (?period=24h|7d|30d|90d)
//	GET    /usage                 Inference usage log (authenticated principal, paginated)
//	GET    /analytics/me          Personal aggregated analytics (any authenticated caller)
//	GET    /analytics             Tenant-wide aggregated analytics (requires platform:analytics:read)
//	GET    /analytics/principals  Per-principal usage summary (requires platform:analytics:read)
//	GET    /analytics/principals/{id}  Full usage breakdown for one principal, admin drill-down (requires platform:analytics:read)
//	GET    /analytics/started-by  Usage of trigger-started runs per person whose event started them (requires platform:analytics:read)
//	GET    /budgets/principals    Per-principal budget status (requires platform:budgets:read)
//	GET    /budgets/runs/{runID}  The ceiling that stopped a run (kora-agents only)
func (c *Controller) Boot(mux *api.Mux) {
	mux.Handle("POST /chat/completions", c.handleChatCompletions)
	mux.Handle("POST /messages", c.handleMessages)
	mux.Handle("POST /embeddings", c.handleEmbeddings)
	mux.Handle("POST /responses", c.handleResponses)
	mux.Handle("POST /systemone", c.handleSystemOne)
	mux.Handle("GET /models", c.handleListModels)
	mux.Handle("GET /usage/stats", c.handleUsageStats)
	mux.Handle("GET /usage/budget", c.handleGetPersonalBudget)
	mux.Handle("GET /usage/run/{runID}", c.handleGetRunUsage)
	mux.Handle("GET /usage/agent-type/{slug}", c.handleAgentInsights)
	mux.Handle("GET /usage/agent-insights", c.handleAgentInsights)
	mux.Handle("GET /usage", c.handleListUsage)
	mux.Handle("GET /analytics/me", c.handleAnalyticsMe)
	mux.Handle("GET /analytics", c.handleAnalytics)
	mux.Handle("GET /analytics/principals", c.handleAnalyticsPrincipals)
	mux.Handle("GET /analytics/principals/{id}", c.handleAnalyticsPrincipalByID)
	mux.Handle("GET /analytics/started-by", c.handleAnalyticsStartedBy)
	mux.Handle("GET /budgets/principals", c.handleListBudgetPrincipals)
	mux.Handle("GET /budgets/runs/{runID}", c.handleGetRunBudget)
}

// connectorClientErrorResponse maps ConnectorError codes that represent a client
// mistake (bad model, invalid request) to their 4xx response. Returns nil when
// err isn't a ConnectorError or its code isn't one of these client-error codes,
// so the caller falls through to the generic sentinel-error switch.
func connectorClientErrorResponse(err error) *api.APIError {
	var connErr *ConnectorError
	if !errors.As(err, &connErr) {
		return nil
	}
	switch connErr.Code {
	case "MODEL_NOT_SUPPORTED":
		// The gateway's own refusal names the route to use instead.
		if errors.Is(err, errRouteCapability) {
			return api.BadRequestError("model_not_supported", connErr.ProviderMessage, nil)
		}
		return api.BadRequestError("model_not_supported",
			"this model is not supported on this endpoint; use POST /v1/chat/completions for non-Anthropic models",
			nil,
		)
	case "INVALID_REQUEST":
		// Pass the provider's original message through so clients receive the
		// same actionable detail they would get from calling the provider directly.
		msg := connErr.ProviderMessage
		if msg == "" {
			msg = "the request was rejected as invalid by the upstream provider"
		}
		return api.BadRequestError("invalid_request", msg, nil)
	}
	return nil
}

// rateLimitedResponse is the 429 for a request the tenant request rate limit
// refused. It is a 429, unlike the budget refusal: the limit is per minute, so
// the wait is short and the agent runtimes' automatic retry, which honors
// Retry-After, is the behavior wanted.
func rateLimitedResponse(err error) *api.APIError {
	resp := api.TooManyRequestsError(api.ErrCodeLimitExceeded,
		"the tenant request rate limit has been reached; retry after the Retry-After interval", nil)
	if limited, ok := errors.AsType[*rateLimitedError](err); ok {
		resp.Message = fmt.Sprintf("the tenant request rate limit of %d requests per minute has been reached; retry after the Retry-After interval", limited.limit)
		resp.Details = map[string]any{"limit": limits.RequestsPerMinute, "max": limited.limit}
		resp.RetryAfter = limited.retryAfter
	}
	return resp
}

// inferenceErrorResponse maps service-layer sentinel errors to API error responses.
// Shared by every dialect handler (chat completions, messages, embeddings, responses).
func inferenceErrorResponse(err error) *api.APIError {
	// ConnectorError codes that map to client errors are handled first so they
	// return the correct 4xx status rather than falling through to the generic
	// ErrProviderError → 503 case.
	if resp := connectorClientErrorResponse(err); resp != nil {
		return resp
	}

	switch {
	case errors.Is(err, ErrTokenParseFailed):
		return api.UnauthorizedError(api.ErrCodeUnauthorized, "invalid or missing platform token", nil)
	case errors.Is(err, ErrBudgetExceeded):
		// 403, not 429: budget exhaustion is not transient — the ceiling holds
		// until the window resets or an admin raises it. Agent runtimes
		// (Claude Code, Codex, OpenCode) auto-retry 429 with minutes of
		// backoff, leaving runs spinning on doomed calls; none retry 403, so
		// the first rejection is final and the run can settle immediately.
		// When checkBudget named the breached ceiling scope(s) (principal, run,
		// delegator, …) the wrapped message is passed through so the run's
		// visible refusal says whose ceiling ended it.
		msg := "budget exceeded: a spending ceiling for this principal or run has been reached"
		if wrapped := err.Error(); wrapped != ErrBudgetExceeded.Error() {
			msg = wrapped
		}
		return &api.APIError{Code: "BUDGET_EXCEEDED", Message: msg, StatusCode: 403}
	case errors.Is(err, ErrRateLimited):
		return rateLimitedResponse(err)
	case errors.Is(err, ErrModelNotFound):
		return api.NotFoundError("model_not_found", err.Error(), nil)
	case errors.Is(err, ErrPolicyDenied):
		// err.Error() carries the OPA deny reason verbatim (e.g.
		// "deny:delegation_required", "deny:no_delegator_grant") when the check
		// produced one — the run-visible surface for distinguishing which leg
		// of the delegated intersection denied. Reasons are decision labels
		// from our own bundle, never upstream secrets, so passing them through
		// mirrors the scope-enforcement middleware's writeForbidden.
		return api.ForbiddenError("policy_denied", err.Error(), nil)
	case errors.Is(err, ErrProviderNotConfigured):
		return api.BadRequestError("provider_not_configured", "the requested provider is not enabled", nil)
	case errors.Is(err, ErrNoProvidersEnabled):
		return api.ServiceUnavailableError("no_providers", "no inference providers are currently available", nil)
	case errors.Is(err, ErrRoutingFailed):
		return api.ServiceUnavailableError("routing_failed", "unable to route request to any provider", nil)
	case errors.Is(err, ErrProviderError):
		var connErr *ConnectorError
		if errors.As(err, &connErr) && connErr.ProviderMessage != "" {
			details := map[string]any{"error_code": connErr.Code}
			return api.ServiceUnavailableError("provider_error", connErr.ProviderMessage, details)
		}
		return api.ServiceUnavailableError("provider_error", "upstream provider returned an error", nil)
	case errors.Is(err, ErrInvalidRequest):
		return api.BadRequestError("invalid_request", "request validation failed", nil)
	default:
		return api.InternalError(api.ErrCodeInternalError, "internal inference gateway error", nil)
	}
}
