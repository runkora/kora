// Package gitlab provides a typed HTTP client for the GitLab API: the OAuth
// code exchange and the user and group member reads account linking needs.
package gitlab

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const (
	tracerName    = "github.com/runkora/kora/backend/internal/platform/clients/gitlab"
	clientTimeout = 10 * time.Second
)

var (
	// ErrUnexpectedStatus is returned when GitLab answers with a status other than 200.
	ErrUnexpectedStatus = errors.New("unexpected status from gitlab")
	// ErrNotFound is returned when GitLab answers 404.
	ErrNotFound = errors.New("gitlab resource not found")
	// ErrRefused is returned when GitLab refuses a code exchange.
	ErrRefused = errors.New("gitlab refused the oauth code")
)

// providerErrors are the sentinels the shared provider calls return.
var providerErrors = httpclient.ProviderErrors{NotFound: ErrNotFound, Unexpected: ErrUnexpectedStatus, Refused: ErrRefused}

// Client is a typed GitLab API client. Every call takes its URL: the endpoints
// are declared per integration.
type Client struct {
	*httpclient.Base
}

// NewClient constructs a GitLab client for the endpoints an Integration in
// namespace declares. pins are the Integration's verified Service addresses.
func NewClient(logger logging.Logger, namespace string, pins map[string]string) *Client {
	return &Client{Base: httpclient.NewForDeclaredEndpoint(tracerName, logger, clientTimeout, namespace, pins)}
}

// NewClientWith constructs a GitLab client on base. Tests use it to reach a
// local server.
func NewClientWith(base *httpclient.Base) *Client {
	return &Client{Base: base}
}

// User is a GitLab account as GET /api/v4/user or a group member read returns it.
type User struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	State    string `json:"state"`
	// MembershipState is "awaiting" for a member waiting for a seat, and empty
	// where GitLab reports none.
	MembershipState string `json:"membership_state"`
	Bot             bool   `json:"bot"`
}

// ExchangeCode redeems a sign-in code at tokenURL with the authorization_code
// grant and returns the user access token.
func (c *Client) ExchangeCode(ctx context.Context, tokenURL, clientID, clientSecret, code, redirectURI string) (string, error) {
	return c.ExchangeAuthorizationCode(ctx, tokenURL, clientID, clientSecret, code, redirectURI, providerErrors)
}

// CurrentUser reads GET /api/v4/user with a user access token.
func (c *Client) CurrentUser(ctx context.Context, apiURL, accessToken string) (User, error) {
	var user User
	_, err := c.call(ctx, httpclient.Request{
		Method: http.MethodGet, BaseURL: strings.TrimRight(apiURL, "/"), Path: "/api/v4/user", Header: bearer(accessToken),
	}, &user)
	return user, err
}

// GroupMember reads GET /api/v4/groups/{group}/members/all/{id}, which
// includes inherited members, with the integration's token. It returns
// ErrNotFound for a user outside the group.
func (c *Client) GroupMember(ctx context.Context, apiURL, token, group string, userID int64) (User, error) {
	var member User
	_, err := c.call(ctx, httpclient.Request{
		Method: http.MethodGet, BaseURL: strings.TrimRight(apiURL, "/"), Path: "/api/v4/groups/{group}/members/all/{id}",
		Params: []string{group, strconv.FormatInt(userID, 10)}, Header: bearer(token),
	}, &member)
	return member, err
}

func bearer(token string) http.Header {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	return header
}

// call sends one request and decodes a 200 answer into dest.
func (c *Client) call(ctx context.Context, req httpclient.Request, dest any) (int, error) {
	return c.CallJSON(ctx, req, dest, providerErrors)
}
