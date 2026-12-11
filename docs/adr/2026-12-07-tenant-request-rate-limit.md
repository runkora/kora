# Tenant Request Rate Limit

**Status:** Accepted  
**Date:** 2026-12-07  
**Deciders:** Justin Wilkin  
**Technical Story:** [Tenant Limits and Fair Scheduling](../prd/tenant-limits-and-fair-scheduling.md). The inference gateway limits the requests per minute of one tenant and returns 429.  

---

## Context

The inference gateway bounds spend with budgets and bounds nothing about request rate. One tenant can send requests fast enough to hold the gateway and the upstream provider quota against every other tenant.

The request path in `backend/internal/inferencegw/controller.go` runs `xAPIKeyMiddleware`, `koraCredentialMiddleware`, `AuthMiddleware`, `DelegationMiddlewareWithBlocklist` and `ScopeEnforcementMiddleware`. The tenant is read from `claims.Kora.TenantID` in `principalFromClaims` (`service.go`) inside each `Service` method. Each method then runs `checkModelPolicy` and `checkBudget`, called at eight sites in `service.go`, one in each `Service` method that takes a request. A stream refuses before the SSE headers are written.

A budget refusal is 403 `BUDGET_EXCEEDED` (the budget refusal in `controller.go`). The 403 is deliberate: agent runtimes retry 429 with minutes of backoff. A request rate limit is transient, and a retry after the window is the correct client behavior.

The repository has no rate limiter. The charts hold EnvoyFilters only for ext_proc, ext_authz and egress. The gateway holds a `storage.RedisClient` with a reachability probe (`main` in `cmd/inference-gateway`). The chart default is `inferenceGateway.replicas: 1` (`inferenceGateway.replicas` in `charts/kora/values.yaml`) and production runs two or more. The gateway does not read the `kora-tenants` registry.

### Goals

*   An install operator sets `limits.requestsPerMinute` on a `KoraTenant`.
*   A tenant over its limit receives 429 with `Retry-After`. Other tenants are unaffected.
*   A tenant with no limit is unaffected.

### Non-Goals

*   Tokens per minute, and limits per agent or per principal.

---

## Decision

**Chosen Option:** Option A, a Redis fixed-window counter in the gateway service.

### Decision 1: Where to Enforce

**Option A (chosen):** A `Service` step before `checkBudget` at the eight call sites, through one helper `checkRateLimit`. A refusal writes no usage row. The `inference_usage_status_check` constraint (`cmd/inference-gateway/migrations/20260910000011_create_inference_usage.sql`) has no `rate_limited` value, and a database write per refused request would load the component that sheds load. Two unlabelled counters record refusals and fail-open checks. The tenant appears in a warning log line and on the request span. [Prometheus Metrics Endpoints](2026-10-06-prometheus-metrics-endpoints.md) forbids tenant labels on the unauthenticated endpoint.

**Option B (rejected):** A controller middleware after `AuthMiddleware`. It refuses before the body of up to 100 MB decodes. It must be scoped to the inference POST routes and reads the tenant a second time. The service step reuses the tenant lookup of the call.

**Option C (rejected):** Rate limiting at the Istio edge. The tenant is in the JWT and not in a header. Envoy local rate limiting is per pod, and global rate limiting needs a separate service, Redis and per-tenant limits pushed into it.

### Decision 2: Counter

**Option A (chosen):** A fixed one-minute window. The key is `rl:rpm:{tenant_id}:{unix_minute}` and one Lua script runs `INCR` and sets `EXPIRE 120` when the result is 1. A tenant can send up to twice its limit across a window boundary.

**Option B (rejected):** A sliding-window counter over two keys. It smooths the boundary and costs a second read. The raw number the operator sets is an approximate ceiling and the boundary burst is acceptable.

**Option C (rejected):** An in-memory counter. The effective limit multiplies by the replica count and resets on rollout.

```go
// requestLimiter counts requests per tenant per minute.
type requestLimiter interface {
	// Allow records one request and reports whether the tenant is within limit.
	// RetryAfter is the time to the next window when the request is refused.
	Allow(ctx context.Context, tenantID string, limit int32, now time.Time) (ok bool, retryAfter time.Duration, err error)
}
```

If Redis is unreachable the limiter allows the request, logs once per transition and increments a metric. `checkBudget` fails open the same way (`checkBudget` in `service.go`). The call is skipped when `Available()` is false. The gateway logs a refusal as one warning per tenant per one-minute window, however many requests the window refuses.

### Decision 3: Source of the Limit

**Option A (chosen):** The `kora-tenants` registry of [Tenant Limits, Placement and Usage](2026-12-07-tenant-limits-placement-and-usage.md) Decision 2. The gateway builds a `declarative.Registry`, the chart mounts the ConfigMap into the gateway Deployment, and the gateway config gains `tenantsPath`. A change reaches the gateway in about one minute.

**Option B (rejected):** The policy bundle. It needs a schema change for a number that is not policy.

**Option C (rejected):** An HTTP client against a tenant endpoint. No such endpoint exists, and it adds a hop and a cache.

### Decision 4: Response

The refusal is `ErrRateLimited`, a package-level sentinel, mapped in `inferenceErrorResponse` to HTTP 429 with code `LIMIT_EXCEEDED`, the one code every tenant limit uses, and details `{"limit":"requests_per_minute","max":N}`. `api.APIError` has no header field. `api.ErrorResponse` gains an optional `RetryAfter` that writes the `Retry-After` header in whole seconds. `writeAnthropicError` and the mid-stream error path add the header. `anthropicErrorType` maps the code to `rate_limit_error`.

`api.ErrCodeTooManyRequests` (`platform/api/error.go`) stays for generic use. The gateway sentinel `ErrRateLimited` is distinct from the client sentinel of the same name in `platform/clients/inference`. The typed client maps any 429 to `ErrRateLimited` (`platform/clients/inference/client.go`). A gateway 429 is therefore indistinguishable there from a provider 429, and the runtime retry behavior fits both.

---

## Implementation

1. Add `limits.requestsPerMinute` handling to the registry accessor, the gateway registry, the chart mount and `tenantsPath`.
2. Add the limiter, its fake-backed unit tests with an injected clock, and a Redis-gated atomicity test.
3. Add `checkRateLimit` at the eight sites, the refusal metric, the 429 mapping and `Retry-After`.
4. Document the limit in `docs/guides/tenants.md`.

The phase is one PR and passes `make check` alone.

---

## Consequences

### Positive

*   The limit holds across gateway replicas.
*   A tenant with no limit adds no Redis call.

### Negative

*   Fixed windows allow the boundary burst.
*   During a Redis outage the limit is not enforced.
*   A gateway 429 and a provider 429 look the same to the typed client.

### Neutral

None at this time.

---

## Related Decisions

*   [Hierarchical Budget Enforcement](2026-06-10-hierarchical-budget-enforcement.md)
*   [Tenant Limits, Placement and Usage](2026-12-07-tenant-limits-placement-and-usage.md)
