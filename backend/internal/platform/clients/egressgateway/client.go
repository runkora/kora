// Package egressgateway is the client for the egress gateway's internal mint
// endpoint, which admits the tool-gateway and kora-triggers.
//
// See docs/adr/2026-12-01-integrations-contract-and-projection.md, section 8.
package egressgateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const (
	tracerName    = "github.com/runkora/kora/backend/internal/platform/clients/egressgateway"
	clientTimeout = 15 * time.Second
)

var (
	// ErrUnexpectedStatus is returned when the egress gateway refuses the mint.
	ErrUnexpectedStatus = errors.New("unexpected status from the egress gateway mint endpoint")
	// ErrMissingToken is returned for a 200 response that carries no token.
	ErrMissingToken = errors.New("egress gateway mint response carries no token")
	// ErrUnavailable is returned with a 5xx, a network failure or a timeout:
	// the mint can succeed when tried again. A 4xx is a refusal and is not.
	ErrUnavailable = errors.New("egress gateway mint endpoint is unavailable")
)

// TokenSource returns the caller's own platform token.
type TokenSource func(context.Context) (string, error)

// Token is a credential minted from a connection. ExpiresAt is zero for a
// credential that does not expire.
type Token struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Client calls the egress gateway's admin listener.
type Client struct {
	*httpclient.Base
	baseURL string
	token   TokenSource
}

// NewClient returns a Client for the admin listener at baseURL, including its
// base path, e.g. "http://kora-egress-gateway.kora-system.svc:8086/api/v1".
func NewClient(baseURL string, token TokenSource, logger logging.Logger) *Client {
	return &Client{Base: httpclient.New(tracerName, logger, clientTimeout), baseURL: baseURL, token: token}
}

// mintRequest is the mint endpoint's request body.
type mintRequest struct {
	TenantID    string            `json:"tenant_id"`
	Permissions map[string]string `json:"permissions,omitempty"`
}

// MintConnectionToken asks for a token minted from the named connection of
// tenantID, with the connection's whole ceiling.
func (c *Client) MintConnectionToken(ctx context.Context, tenantID, connection string) (Token, error) {
	return c.MintNarrowedToken(ctx, tenantID, connection, nil)
}

// MintNarrowedToken asks for a token narrowed to permissions, such as
// {"checks": "write"} for a GitHub App connection. A permission above the
// connection's ceiling is refused. The token is never logged or put on a span.
func (c *Client) MintNarrowedToken(ctx context.Context, tenantID, connection string, permissions map[string]string) (Token, error) {
	self, err := c.token(ctx)
	if err != nil {
		return Token{}, fmt.Errorf("%w: get platform token: %w", ErrUnavailable, err)
	}
	body, err := c.EncodeJSON(mintRequest{TenantID: tenantID, Permissions: permissions})
	if err != nil {
		return Token{}, fmt.Errorf("encode mint request: %w", err)
	}
	header := http.Header{"Authorization": {"Bearer " + self}, "Content-Type": {"application/json"}}

	_, span, resp, err := c.Do(ctx, httpclient.Request{
		Method: http.MethodPost, BaseURL: c.baseURL, Path: "/internal/connections/{name}/token",
		Params: []string{connection}, Header: header, Body: body,
	})
	defer span.End()
	if err != nil {
		return Token{}, fmt.Errorf("%w: mint connection token: %w", ErrUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		err := c.HandleErrorResponse(span, resp, ErrUnexpectedStatus)
		if resp.StatusCode >= http.StatusInternalServerError {
			err = fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		return Token{}, err
	}
	var tok Token
	if err := c.DecodeJSON(span, resp, &tok); err != nil {
		return Token{}, err
	}
	if tok.Token == "" {
		return Token{}, c.RecordError(span, ErrMissingToken)
	}
	return tok, nil
}
