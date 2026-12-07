package limits

import (
	"context"
	"net/http"
	"time"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/logging"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
)

// Usage is the tenant's use of one limit, as kora-agents writes it into the
// status of the tenant's KoraTenant and serves it on GET /api/v1/tenant/usage.
// The JSON shape is the one of the operator's LimitUsage.
type Usage struct {
	// Used is the current count.
	Used int64 `json:"used"`
	// Limit is the ceiling Used was measured against.
	Limit int64 `json:"limit"`
	// Level is the highest of 0, 50, 80 and 100 that Used has reached of Limit.
	Level int32 `json:"level"`
	// UpdatedAt is when kora-agents last wrote the entry.
	UpdatedAt time.Time `json:"updatedAt"`
}

// Level returns the highest threshold, from 0, 50, 80 and 100, that used has
// reached of max. A limit of 0 or less refuses every create, so it is always at
// 100. The arithmetic is integer, as in Crossed.
func Level(used, max int64) int32 {
	if max <= 0 {
		return 100
	}
	// Integer arithmetic keeps the test exact: use*100 >= level*max.
	switch {
	case used*100 >= 100*max:
		return 100
	case used*100 >= 80*max:
		return 80
	case used*100 >= 50*max:
		return 50
	}
	return 0
}

// UsageComponent is the SYSTEM principal that reads the count endpoints, from
// its SPIFFE ID /system/kora-agents.
const UsageComponent = "kora-agents"

// UsageCountPath is the path of a count endpoint under the service's base
// path. The edge never routes it, and only kora-agents may call it.
func UsageCountPath(name string) string { return "/internal/usage/" + name }

// CountResponse is the body of a count endpoint.
type CountResponse struct {
	Used int64 `json:"used"`
}

// Counter counts one kind of resource of a tenant.
type Counter func(ctx context.Context, tenantID string) (int64, error)

// UsageController serves one count endpoint, GET /internal/usage/{name}?tenant_id=,
// to kora-agents. The service that owns the table counts, and kora-agents
// writes the result into the tenant's status.
type UsageController struct {
	name   string
	count  Counter
	auth   mw.Middleware
	logger logging.Logger
}

// NewUsageController serves the count of the limit name. auth verifies the
// platform token, and the controller admits only kora-agents.
func NewUsageController(name string, count Counter, auth mw.Middleware, logger logging.Logger) *UsageController {
	return &UsageController{name: name, count: count, auth: auth, logger: logger}
}

// GroupedBy leaves the path explicit in Boot.
func (c *UsageController) GroupedBy() string { return "" }

// Middleware verifies the platform token and admits only kora-agents.
func (c *UsageController) Middleware() mw.MiddlewareHandler {
	return mw.MiddlewareChain(c.auth, mw.RequireSystemCaller(c.logger, UsageComponent))
}

// Boot registers the count route.
func (c *UsageController) Boot(mux *api.Mux) {
	mux.Handle("GET "+UsageCountPath(c.name), c.handleCount)
}

func (c *UsageController) handleCount(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	tenantID := r.URL.Query().Get("tenant_id")
	if tenantID == "" {
		api.ErrorResponse(ctx, w, c.logger, api.ValidationError(api.ErrCodeMissingField, "tenant_id is required", map[string]any{"field": "tenant_id"}), nil)
		return
	}
	n, err := c.count(ctx, tenantID)
	if err != nil {
		api.ErrorResponse(ctx, w, c.logger, api.InternalError(api.ErrCodeInternalError, "failed to count "+c.name, nil), err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, CountResponse{Used: n})
}
