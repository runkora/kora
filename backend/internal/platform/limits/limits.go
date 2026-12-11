// Package limits holds the refusal contract for tenant limits: the typed
// error a service returns when an action would pass a limit set on the
// tenant's KoraTenant, the writer that turns it into a response, and the
// threshold arithmetic behind the limit events.
//
// See docs/adr/2026-12-07-tenant-limits-placement-and-usage.md.
package limits

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// The names of the limits. They appear in the refusal details, in the limit
// events and as the keys of the tenant's usage status. SandboxSize and
// RequestsPerMinute name a refusal only: they are configured values with no
// running total, so no event or usage entry carries them.
const (
	Agents              = "agents"
	Triggers            = "triggers"
	Roles               = "roles"
	ConcurrentRuns      = "concurrent_runs"
	ConcurrentSandboxes = "concurrent_sandboxes"
	SandboxSize         = "sandbox_size"
	RequestsPerMinute   = "requests_per_minute"
)

// ErrLimitExceeded is the sentinel every *ExceededError matches with errors.Is,
// for callers that only need to know a limit refused the action.
var ErrLimitExceeded = errors.New("tenant limit exceeded")

// ExceededError reports that an action would pass a tenant limit.
type ExceededError struct {
	// Limit is the name of the limit, one of the constants of this package.
	Limit string
	// Max is the value of the limit.
	Max int64
	// Current is the use of the limit when the action was refused.
	Current int64
	// Dimension names the part of a limit that has several, such as the cpu of
	// a sandbox size. It is empty for a count limit.
	Dimension string
	// MaxText and CurrentText are Max and Current as the quantity strings the
	// tenant wrote, for a limit whose values are not counts. Max and Current
	// hold them in base units: millicores for cpu, bytes for memory and disk.
	MaxText, CurrentText string
}

// Error describes the refusal in the words a tenant admin reads.
func (e *ExceededError) Error() string {
	if e.Dimension != "" {
		return fmt.Sprintf("the tenant %s limit for %s is %s, and %s is above it", e.display(), e.Dimension, e.MaxText, e.CurrentText)
	}
	return fmt.Sprintf("the tenant limit of %d %s is reached", e.Max, e.display())
}

// Is makes errors.Is(err, ErrLimitExceeded) true for every ExceededError.
func (e *ExceededError) Is(target error) bool {
	return target == ErrLimitExceeded
}

// display is the limit name as prose: concurrent_runs reads "concurrent runs".
func (e *ExceededError) display() string {
	return strings.ReplaceAll(e.Limit, "_", " ")
}

// Write answers a request with a refusal for err and the code LIMIT_EXCEEDED,
// with the limit, its value and the current use in the details. A count or
// size refusal is 403: it is not transient, so a client that retries 429 does
// not retry it. A request rate refusal is 429, because the window passes and a
// retry can succeed.
func Write(ctx context.Context, w http.ResponseWriter, logger logging.Logger, err *ExceededError) {
	details := map[string]any{
		"limit":   err.Limit,
		"max":     err.Max,
		"current": err.Current,
	}
	if err.Dimension != "" {
		details["dimension"] = err.Dimension
		details["max_text"] = err.MaxText
		details["current_text"] = err.CurrentText
	}
	var apiErr *api.APIError
	if err.Limit == RequestsPerMinute {
		apiErr = api.TooManyRequestsError(api.ErrCodeLimitExceeded, err.Error(), details)
	} else {
		apiErr = api.ForbiddenError(api.ErrCodeLimitExceeded, err.Error(), details)
	}
	api.ErrorResponse(ctx, w, logger, apiErr, err)
}

// Levels are the percentages of a limit at which a threshold event fires.
var Levels = [...]int{50, 80, 100}

// atLevel reports whether used has reached level percent of max. The arithmetic is integer, so the test is
// exact: used*100 >= level*max. Level and Crossed both decide through it.
func atLevel(used int64, level int, max int64) bool { return used*100 >= int64(level)*max }

// Crossed returns the levels that a change in use from before to after
// passes, lowest first. A level is crossed when before is under it and after
// is at or over it, so use that stays at a level does not cross it again and
// use that falls and climbs again crosses it again. A limit of 0 or less has
// no levels.
func Crossed(before, after, max int64) []int {
	if max <= 0 {
		return nil
	}
	var crossed []int
	for _, level := range Levels {
		if !atLevel(before, level, max) && atLevel(after, level, max) {
			crossed = append(crossed, level)
		}
	}
	return crossed
}
