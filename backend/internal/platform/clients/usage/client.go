// Package usage is the typed client for the count endpoints that kora-triggers and
// policy-service serve. kora-agents reads a tenant's trigger and role counts through
// it and writes them into the usage status of the tenant's KoraTenant.
//
// See docs/adr/2026-12-07-tenant-limits-placement-and-usage.md, Decision 10.
package usage

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	"github.com/runkora/kora/backend/internal/platform/limits"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const (
	tracerName    = "github.com/runkora/kora/backend/internal/platform/clients/usage"
	clientTimeout = 10 * time.Second
	// basePath is the base path of the services that serve a count endpoint.
	basePath = "/api/v1"
)

// ErrUnexpectedStatus is the span status and error type of a count endpoint that
// answers with anything but 200. The status and limit name ride in the wrapped error.
var ErrUnexpectedStatus = errors.New("unexpected status from count endpoint")

// Client reads the count endpoint of one limit as this binary's SYSTEM identity.
type Client struct {
	*httpclient.Base
	baseURL string
	name    string
	token   func(context.Context) (string, error)
}

// NewClient targets the count endpoint of the limit name on the service at baseURL,
// such as "http://kora-triggers.kora-system.svc", and sends the platform token that
// token returns.
func NewClient(baseURL, name string, token func(context.Context) (string, error), logger logging.Logger) *Client {
	return &Client{Base: httpclient.New(tracerName, logger, clientTimeout), baseURL: baseURL, name: name, token: token}
}

// Count returns the number of resources the tenant has, counted as the limit admits a create.
func (c *Client) Count(ctx context.Context, tenantID string) (int64, error) {
	tok, err := c.token(ctx)
	if err != nil {
		return 0, fmt.Errorf("get bearer token for %s count: %w", c.name, err)
	}
	header := http.Header{}
	header.Set("Authorization", "Bearer "+tok)

	_, span, resp, err := c.Do(ctx, httpclient.Request{
		Method: http.MethodGet, BaseURL: c.baseURL, Path: basePath + limits.UsageCountPath(c.name),
		Query: url.Values{"tenant_id": {tenantID}}, Header: header,
	})
	defer span.End()
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("count %s: %w", c.name, c.HandleErrorResponse(span, resp, ErrUnexpectedStatus))
	}
	var out limits.CountResponse
	if err := c.DecodeJSON(span, resp, &out); err != nil {
		return 0, fmt.Errorf("decode %s count: %w", c.name, err)
	}
	return out.Used, nil
}
