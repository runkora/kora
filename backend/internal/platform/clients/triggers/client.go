// Package triggers is the typed client for the kora-triggers usage endpoint.
// kora-agents reads the tenant's trigger count through it and writes the count
// into the usage status of the tenant's KoraTenant.
//
// See docs/adr/2026-12-07-tenant-limits-placement-and-usage.md, Decision 10.
package triggers

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const (
	tracerName    = "github.com/runkora/kora/backend/internal/platform/clients/triggers"
	clientTimeout = 10 * time.Second
)

// Client reads kora-triggers as this binary's SYSTEM identity.
type Client struct {
	*httpclient.Base
	baseURL string
	token   func(context.Context) (string, error)
}

// NewClient targets the kora-triggers base URL, such as
// "http://kora-triggers.kora-system.svc", and sends the platform token that
// token returns.
func NewClient(baseURL string, token func(context.Context) (string, error), logger logging.Logger) *Client {
	return &Client{Base: httpclient.New(tracerName, logger, clientTimeout), baseURL: baseURL, token: token}
}

// CountTriggers returns the number of triggers the tenant has.
func (c *Client) CountTriggers(ctx context.Context, tenantID string) (int64, error) {
	tok, err := c.token(ctx)
	if err != nil {
		return 0, fmt.Errorf("get bearer token for trigger count: %w", err)
	}
	header := http.Header{}
	header.Set("Authorization", "Bearer "+tok)

	_, span, resp, err := c.Do(ctx, httpclient.Request{
		Method: http.MethodGet, BaseURL: c.baseURL, Path: "/api/v1/internal/usage/triggers",
		Query: url.Values{"tenant_id": {tenantID}}, Header: header,
	})
	defer span.End()
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, c.HandleErrorResponse(span, resp, fmt.Errorf("count triggers failed: status %d", resp.StatusCode))
	}
	var out struct {
		Used int64 `json:"used"`
	}
	if err := c.DecodeJSON(span, resp, &out); err != nil {
		return 0, fmt.Errorf("decode trigger count: %w", err)
	}
	return out.Used, nil
}
