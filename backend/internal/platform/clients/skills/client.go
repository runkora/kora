// Package skills is the typed client for skills-service's internal bundle
// routes. kora-agents calls them as its SYSTEM identity.
//
// See docs/adr/2026-11-26-skill-bundles.md, Decisions 3 and 5.
package skills

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const tracerName = "github.com/runkora/kora/backend/internal/platform/clients/skills"

var (
	// ErrUnexpectedStatus is a response skills-service did not answer with 200.
	ErrUnexpectedStatus = errors.New("unexpected status from skills-service")
	errToken            = errors.New("no token for skills-service")
)

// Client calls skills-service with the platform token token returns.
type Client struct {
	*httpclient.Base
	baseURL string
	token   func(context.Context) (string, error)
}

// requestTimeout bounds each call. It leaves a run's start attempt time to create the session after resolving.
const requestTimeout = 10 * time.Second

// NewClient calls baseURL with the platform token token returns.
func NewClient(baseURL string, token func(context.Context) (string, error), logger logging.Logger) *Client {
	return &Client{Base: httpclient.New(tracerName, logger, requestTimeout), baseURL: baseURL, token: token}
}

// RunSkills is the skills a run starts with, by bundle and by skill. Error is
// set on a run's record when skills-service did not answer.
type RunSkills struct {
	Bundles []RunBundle `json:"bundles"`
	Skills  []RunSkill  `json:"skills"`
	Error   string      `json:"error,omitempty"`
}

// RunBundle is one bundle of a run and the skills of it that resolved.
type RunBundle struct {
	Slug   string     `json:"slug"`
	Name   string     `json:"name"`
	Skills []SkillRef `json:"skills"`
}

// SkillRef names one skill by its Marketplace slug and folder path.
type SkillRef struct {
	Marketplace string `json:"marketplace"`
	Path        string `json:"path"`
}

// RunSkill is one skill of a run. Files maps each path in the skill folder to
// its content, and Executable lists the paths with mode 100755. Error is set,
// and Files empty, for a skill not delivered.
type RunSkill struct {
	Marketplace string            `json:"marketplace"`
	Path        string            `json:"path"`
	Name        string            `json:"name,omitempty"`
	Commit      string            `json:"commit,omitempty"`
	Bundles     []string          `json:"bundles"`
	Files       map[string]string `json:"files,omitempty"`
	Executable  []string          `json:"executable,omitempty"`
	Error       string            `json:"error,omitempty"`
}

// ResolveRunSkills resolves a run's bundles to their skills with content.
func (c *Client) ResolveRunSkills(ctx context.Context, tenantID string, bundles []string) (RunSkills, error) {
	tok, err := c.token(ctx)
	if err != nil {
		return RunSkills{}, fmt.Errorf("%w: %w", errToken, err)
	}
	body, err := c.EncodeJSON(map[string]any{"tenant_id": tenantID, "bundles": bundles})
	if err != nil {
		return RunSkills{}, fmt.Errorf("encode run skills request: %w", err)
	}
	_, span, resp, err := c.Do(ctx, httpclient.Request{
		Method: http.MethodPost, BaseURL: c.baseURL, Path: "/internal/v1/runs/skills", Body: body,
		Header: http.Header{"Authorization": {"Bearer " + tok}, "Content-Type": {"application/json"}},
	})
	defer span.End()
	if err != nil {
		return RunSkills{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return RunSkills{}, c.HandleErrorResponse(span, resp, ErrUnexpectedStatus)
	}
	var out RunSkills
	if err := c.DecodeJSON(span, resp, &out); err != nil {
		return RunSkills{}, err
	}
	return out, nil
}

// BundleSlugs returns the slugs of the tenant's skill bundles.
func (c *Client) BundleSlugs(ctx context.Context, tenantID string) ([]string, error) {
	tok, err := c.token(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errToken, err)
	}
	_, span, resp, err := c.Do(ctx, httpclient.Request{
		Method: http.MethodGet, BaseURL: c.baseURL, Path: "/internal/v1/bundles",
		Query:  url.Values{"tenant": {tenantID}},
		Header: http.Header{"Authorization": {"Bearer " + tok}},
	})
	defer span.End()
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, c.HandleErrorResponse(span, resp, ErrUnexpectedStatus)
	}
	var out struct {
		Bundles []string `json:"bundles"`
	}
	if err := c.DecodeJSON(span, resp, &out); err != nil {
		return nil, err
	}
	return out.Bundles, nil
}
