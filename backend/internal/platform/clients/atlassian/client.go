// Package atlassian provides a typed HTTP client for Atlassian Cloud: the
// OAuth code exchange, the signed-in account read and the Jira user read
// account linking needs.
package atlassian

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const (
	tracerName    = "github.com/runkora/kora/backend/internal/platform/clients/atlassian"
	clientTimeout = 10 * time.Second
)

var (
	// ErrUnexpectedStatus is returned when Atlassian answers with a status other than 200.
	ErrUnexpectedStatus = errors.New("unexpected status from atlassian")
	// ErrNotFound is returned when Atlassian answers 404.
	ErrNotFound = errors.New("atlassian resource not found")
	// ErrRefused is returned when Atlassian refuses a code exchange.
	ErrRefused = errors.New("atlassian refused the oauth code")
)

// providerErrors are the sentinels the shared provider calls return.
var providerErrors = httpclient.ProviderErrors{NotFound: ErrNotFound, Unexpected: ErrUnexpectedStatus, Refused: ErrRefused}

// Client is a typed Atlassian Cloud client. Every call takes its URL.
type Client struct {
	*httpclient.Base
}

// NewClient constructs an Atlassian client for an Integration in namespace.
// pins are the Integration's verified Service addresses.
func NewClient(logger logging.Logger, namespace string, pins map[string]string) *Client {
	return &Client{Base: httpclient.NewForDeclaredEndpoint(tracerName, logger, clientTimeout, namespace, pins)}
}

// NewClientWith constructs an Atlassian client on base. Tests use it to reach
// a local server.
func NewClientWith(base *httpclient.Base) *Client {
	return &Client{Base: base}
}

// Me is the signed-in account GET /me returns.
type Me struct {
	AccountID     string `json:"account_id"`
	Name          string `json:"name"`
	AccountStatus string `json:"account_status"`
}

// User is a Jira user as GET /rest/api/3/user returns it.
type User struct {
	AccountID        string `json:"accountId"`
	AccountType      string `json:"accountType"`
	Active           bool   `json:"active"`
	ApplicationRoles struct {
		Size int `json:"size"`
	} `json:"applicationRoles"`
}

// ExchangeCode redeems a sign-in code at tokenURL with the authorization_code
// grant and returns the user access token.
func (c *Client) ExchangeCode(ctx context.Context, tokenURL, clientID, clientSecret, code, redirectURI string) (string, error) {
	return c.ExchangeAuthorizationCode(ctx, tokenURL, clientID, clientSecret, code, redirectURI, providerErrors)
}

// CurrentUser reads GET /me with a user access token.
func (c *Client) CurrentUser(ctx context.Context, apiURL, accessToken string) (Me, error) {
	var me Me
	_, err := c.CallJSON(ctx, httpclient.Request{
		Method: http.MethodGet, BaseURL: strings.TrimRight(apiURL, "/"), Path: "/me", Header: bearer(accessToken),
	}, &me, providerErrors)
	return me, err
}

// JiraUser reads GET /ex/jira/{cloudId}/rest/api/3/user with the product
// roles the user holds on the site, with the integration's key. It returns
// ErrNotFound for an account the site does not know.
func (c *Client) JiraUser(ctx context.Context, apiURL, key, cloudID, accountID string) (User, error) {
	var user User
	_, err := c.CallJSON(ctx, httpclient.Request{
		Method: http.MethodGet, BaseURL: strings.TrimRight(apiURL, "/"), Path: "/ex/jira/{cloudId}/rest/api/3/user",
		Params: []string{cloudID}, Query: url.Values{"accountId": {accountID}, "expand": {"applicationRoles"}},
		Header: bearer(key),
	}, &user, providerErrors)
	return user, err
}

func bearer(token string) http.Header {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	return header
}
