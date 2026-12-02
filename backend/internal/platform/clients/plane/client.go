// Package plane provides a typed HTTP client for the Plane API: the OAuth code
// exchange and the user and workspace member reads account linking needs.
package plane

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const (
	tracerName    = "github.com/runkora/kora/backend/internal/platform/clients/plane"
	clientTimeout = 10 * time.Second
)

var (
	// ErrUnexpectedStatus is returned when Plane answers with a status other than 200.
	ErrUnexpectedStatus = errors.New("unexpected status from plane")
	// ErrNotFound is returned when Plane answers 404.
	ErrNotFound = errors.New("plane resource not found")
	// ErrRefused is returned when Plane refuses a code exchange.
	ErrRefused = errors.New("plane refused the oauth code")
)

// providerErrors are the sentinels the shared provider calls return.
var providerErrors = httpclient.ProviderErrors{NotFound: ErrNotFound, Unexpected: ErrUnexpectedStatus, Refused: ErrRefused}

// Client is a typed Plane API client. Every call takes its URL: the endpoints
// are declared per integration.
type Client struct {
	*httpclient.Base
}

// NewClient constructs a Plane client for the endpoints an Integration in
// namespace declares. pins are the Integration's verified Service addresses.
// It checks the address of every connection and holds none.
func NewClient(logger logging.Logger, namespace string, pins map[string]string) *Client {
	return &Client{Base: httpclient.NewForDeclaredEndpoint(tracerName, logger, clientTimeout, namespace, pins)}
}

// NewClientWith constructs a Plane client on base. Tests use it to reach a
// local server.
func NewClientWith(base *httpclient.Base) *Client {
	return &Client{Base: base}
}

// User is a Plane account: the user GET /users/me/ returns, or one workspace
// member.
type User struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	FirstName   string `json:"first_name"`
	LastName    string `json:"last_name"`
	// IsActive and IsBot are reported for workspace members only. A missing
	// is_active reads as active.
	IsActive *bool `json:"is_active"`
	IsBot    bool  `json:"is_bot"`
}

// ExchangeCode redeems a sign-in code at tokenURL with the authorization_code
// grant and returns the user access token.
func (c *Client) ExchangeCode(ctx context.Context, tokenURL, clientID, clientSecret, code, redirectURI string) (string, error) {
	return c.ExchangeAuthorizationCode(ctx, tokenURL, clientID, clientSecret, code, redirectURI, providerErrors)
}

// CurrentUser reads GET /api/v1/users/me/ with a user access token.
func (c *Client) CurrentUser(ctx context.Context, apiURL, accessToken string) (User, error) {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+accessToken)
	var user User
	_, err := c.call(ctx, httpclient.Request{
		Method: http.MethodGet, BaseURL: strings.TrimRight(apiURL, "/"), Path: "/api/v1/users/me/", Header: header,
	}, &user)
	return user, err
}

// WorkspaceMembers reads GET /api/v1/workspaces/{slug}/members/ with a
// workspace API token.
func (c *Client) WorkspaceMembers(ctx context.Context, apiURL, apiToken, slug string) ([]User, error) {
	header := http.Header{}
	header.Set("X-API-Key", apiToken)
	var members []User
	_, err := c.call(ctx, httpclient.Request{
		Method: http.MethodGet, BaseURL: strings.TrimRight(apiURL, "/"), Path: "/api/v1/workspaces/{slug}/members/",
		Params: []string{slug}, Header: header,
	}, &members)
	return members, err
}

// ProjectIdentifier reads a project's identifier, such as FAC, from
// GET /api/v1/workspaces/{slug}/projects/{id}/ with a workspace API token.
func (c *Client) ProjectIdentifier(ctx context.Context, apiURL, apiToken, slug, projectID string) (string, error) {
	header := http.Header{}
	header.Set("X-API-Key", apiToken)
	var project struct {
		Identifier string `json:"identifier"`
	}
	_, err := c.call(ctx, httpclient.Request{
		Method: http.MethodGet, BaseURL: strings.TrimRight(apiURL, "/"), Path: "/api/v1/workspaces/{slug}/projects/{id}/",
		Params: []string{slug, projectID}, Header: header,
	}, &project)
	return project.Identifier, err
}

// call sends one request and decodes a 200 answer into dest.
func (c *Client) call(ctx context.Context, req httpclient.Request, dest any) (int, error) {
	return c.CallJSON(ctx, req, dest, providerErrors)
}
