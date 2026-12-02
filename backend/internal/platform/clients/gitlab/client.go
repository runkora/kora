// Package gitlab provides a typed HTTP client for the GitLab API: the OAuth
// code exchange and the user and group member reads account linking needs.
package gitlab

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const (
	tracerName    = "github.com/runkora/kora/backend/internal/platform/clients/gitlab"
	clientTimeout = 10 * time.Second
	// maxBody bounds an answer from an endpoint an Integration declares.
	maxBody = 1 << 20
)

var (
	// ErrUnexpectedStatus is returned when GitLab answers with a status other than 200.
	ErrUnexpectedStatus = errors.New("unexpected status from gitlab")
	// ErrNotFound is returned when GitLab answers 404.
	ErrNotFound = errors.New("gitlab resource not found")
	// ErrRefused is returned when GitLab refuses a code exchange.
	ErrRefused = errors.New("gitlab refused the oauth code")
)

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
	u, err := url.Parse(tokenURL)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%w: %q is not an absolute URL", httpclient.ErrBuildRequest, tokenURL)
	}
	form := url.Values{
		"grant_type": {"authorization_code"}, "client_id": {clientID}, "client_secret": {clientSecret},
		"code": {code}, "redirect_uri": {redirectURI},
	}
	header := http.Header{}
	header.Set("Content-Type", "application/x-www-form-urlencoded")
	header.Set("Accept", "application/json")
	var out struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
	}
	status, err := c.call(ctx, httpclient.Request{
		Method: http.MethodPost, BaseURL: u.Scheme + "://" + u.Host, Path: u.Path, Header: header, Body: strings.NewReader(form.Encode()),
	}, &out)
	switch {
	case status == http.StatusBadRequest || status == http.StatusUnauthorized:
		return "", fmt.Errorf("%w: status %d", ErrRefused, status)
	case err != nil:
		return "", err
	case out.AccessToken == "":
		return "", fmt.Errorf("%w: %s", ErrRefused, httpclient.ProviderErrorCode(out.Error))
	}
	return out.AccessToken, nil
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

// call sends one request and decodes a 200 answer into dest. It returns the
// status GitLab answered with, or 0 when no answer came.
func (c *Client) call(ctx context.Context, req httpclient.Request, dest any) (int, error) {
	_, span, resp, err := c.Do(ctx, req)
	defer span.End()
	if err != nil {
		return 0, fmt.Errorf("gitlab %s call: %w", req.Path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return resp.StatusCode, c.RecordError(span, ErrNotFound)
	default:
		// The body is left unread: an endpoint that echoes the request would
		// put the client secret or the token in the span and the log.
		return resp.StatusCode, fmt.Errorf("%w: status %d", c.RecordError(span, ErrUnexpectedStatus), resp.StatusCode)
	}
	resp.Body = http.MaxBytesReader(nil, resp.Body, maxBody)
	return resp.StatusCode, c.DecodeJSON(span, resp, dest)
}
