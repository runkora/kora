package agents

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/observability"
	"github.com/runkora/kora/backend/internal/platform/usagewindow"
)

const skillUsagePageSize = 8

var (
	errSkillUsageQuery = errors.New("invalid skill usage query")
	errSpanSkillUsage  = errors.New("read skill usage")
	usageSlug          = regexp.MustCompile("^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$")
)

// SkillUsageQuery selects one attachment. History filters only narrow the page and its count.
type SkillUsageQuery struct {
	Bundle, Marketplace, Path      string
	Start, End                     time.Time
	Bucket                         time.Duration
	Agents, Skills, Bundles, Calls []string
	Search                         string
	ByCalls, Ascending             bool
	Page                           int
}

type usageTotals struct {
	Attached int64      `json:"attached"`
	Used     int64      `json:"used"`
	Calls    int64      `json:"calls"`
	Latest   *time.Time `json:"latest,omitempty"`
}

type usageGroup struct {
	usageTotals
	Key  string `json:"key"`
	Name string `json:"name"`
}

type usageBucket struct {
	At       int64 `json:"at"`
	Attached int64 `json:"attached"`
	Used     int64 `json:"used"`
}

type invokedSkill struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

type skillUsageRun struct {
	ID          string         `json:"id"`
	At          int64          `json:"at"`
	Agent       string         `json:"agent"`
	AgentSlug   string         `json:"agent_slug"`
	Calls       int64          `json:"calls"`
	Skills      []invokedSkill `json:"skills"`
	Title       string         `json:"title"`
	Bundles     []string       `json:"bundles"`
	Name        string         `json:"name,omitempty"`
	Marketplace string         `json:"marketplace,omitempty"`
	Commit      string         `json:"commit,omitempty"`
}

// SkillUsage reports the viewer's full period and one page of matching runs.
type SkillUsage struct {
	Total   usageTotals     `json:"total"`
	Single  int64           `json:"single"`
	Repeats int64           `json:"repeats"`
	Buckets []usageBucket   `json:"buckets"`
	Agents  []usageGroup    `json:"agents"`
	Skills  []usageGroup    `json:"skills"`
	Bundles []usageGroup    `json:"bundles"`
	Runs    []skillUsageRun `json:"runs"`
	Matches int64           `json:"matches"`
}

func validateUsageFields(v url.Values) error {
	for field, values := range v {
		if len(values) > 1 && field != "agent" && field != "skill" && field != "in_bundle" && field != "calls" {
			return fmt.Errorf("%w: repeated %s", errSkillUsageQuery, field)
		}
		for _, value := range values {
			if value == "" || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
				return fmt.Errorf("%w: invalid %s", errSkillUsageQuery, field)
			}
		}
	}
	return nil
}

func (q SkillUsageQuery) validateSubject() error {
	if q.Bundle != "" {
		if !usageSlug.MatchString(q.Bundle) || q.Marketplace != "" || q.Path != "" {
			return fmt.Errorf("%w: expected one bundle or skill", errSkillUsageQuery)
		}
	} else if !usageSlug.MatchString(q.Marketplace) || !fs.ValidPath(q.Path) || q.Path == "." {
		return fmt.Errorf("%w: expected a marketplace and skill path", errSkillUsageQuery)
	}
	for _, mode := range q.Calls {
		switch mode {
		case "none", "one", "multiple", "repeated", "used", "unused", "undelivered":
		default:
			return fmt.Errorf("%w: invalid calls filter", errSkillUsageQuery)
		}
	}
	return nil
}

func (q *SkillUsageQuery) parseOrder(v url.Values) error {
	if page := v.Get("page"); page != "" {
		n, err := strconv.ParseUint(page, 10, 31)
		if err != nil {
			return fmt.Errorf("%w: invalid page", errSkillUsageQuery)
		}
		q.Page = int(n)
	}
	if sort := v.Get("sort"); sort != "" && sort != "at" && sort != "calls" {
		return fmt.Errorf("%w: invalid sort", errSkillUsageQuery)
	}
	if dir := v.Get("dir"); dir != "" && dir != "asc" && dir != "desc" {
		return fmt.Errorf("%w: invalid direction", errSkillUsageQuery)
	}
	q.ByCalls = v.Get("sort") == "calls"
	q.Ascending = v.Get("dir") == "asc"
	return nil
}

func parseSkillUsage(v url.Values, now time.Time) (SkillUsageQuery, error) {
	q := SkillUsageQuery{Bundle: v.Get("bundle"), Marketplace: v.Get("marketplace"), Path: v.Get("path"),
		Agents: v["agent"], Skills: v["skill"], Bundles: v["in_bundle"], Calls: v["calls"],
		Search: strings.TrimPrefix(strings.TrimSpace(v.Get("q")), "#")}
	if err := validateUsageFields(v); err != nil {
		return q, err
	}
	if err := q.validateSubject(); err != nil {
		return q, err
	}
	if err := q.parseOrder(v); err != nil {
		return q, err
	}
	// Skills opens on 30 days. The shared Agents report opens on seven.
	period, err := usagewindow.Parse(v.Get("period"))
	if err != nil {
		return q, err
	}
	if !v.Has("period") {
		period = usagewindow.Period30d
	}
	// The Skills chart has one point per UTC hour or day, including the
	// current partial bucket. Only the period length comes from usagewindow.
	q.Bucket = 24 * time.Hour
	if period == usagewindow.Period24h {
		q.Bucket = time.Hour
	}
	q.End = now.UTC()
	q.Start = usagewindow.For(period, q.End.Truncate(q.Bucket).Add(q.Bucket)).Start
	return q, nil
}

// The controller's ScopeEnforcementMiddleware checks skills:read before
// this handler. SkillUsage then limits the report to readable runs.
func (c *Controller) handleSkillUsage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q, err := parseSkillUsage(r.URL.Query(), time.Now())
	if err != nil {
		api.ErrorResponse(ctx, w, c.logger, api.ValidationError(api.ErrCodeInvalidField, err.Error(), nil), err)
		return
	}
	out, err := c.runs.SkillUsage(ctx, q)
	if err != nil {
		api.ErrorResponse(ctx, w, c.logger, api.InternalError(api.ErrCodeInternalError, "failed to read skill usage", nil), err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, out)
}

// SkillUsage applies the same run visibility as ListRuns to every measure.
func (s *RunService) SkillUsage(ctx context.Context, q SkillUsageQuery) (SkillUsage, error) {
	tenantID := tenantFromContext(ctx)
	ctx, span := agentsTracer.Start(ctx, "agents.SkillUsage")
	defer span.End()
	scope, err := s.readableRunScope(ctx, tenantID)
	if err != nil {
		observability.RecordFailure(span, err, errSpanRunScope)
		return SkillUsage{}, err
	}
	out, err := s.repo.ReadSkillUsage(ctx, tenantID, scope, q)
	if err != nil {
		observability.RecordFailure(span, err, errSpanSkillUsage)
	}
	return out, err
}
