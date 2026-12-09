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

// NewClient calls baseURL with the platform token token returns.
func NewClient(baseURL string, token func(context.Context) (string, error), logger logging.Logger) *Client {
	return &Client{Base: httpclient.New(tracerName, logger, 10*time.Second), baseURL: baseURL, token: token}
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
