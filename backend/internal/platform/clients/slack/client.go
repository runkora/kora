// Package slack provides a typed HTTP client for the Slack Web API, limited to
// the calls account linking needs: the Sign in with Slack code exchange, the
// signed-in account and one user's profile.
package slack

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const (
	tracerName    = "github.com/runkora/kora/backend/internal/platform/clients/slack"
	clientTimeout = 10 * time.Second
	// maxBody bounds an answer from an endpoint an Integration declares.
	maxBody = 1 << 20
	// maxProviderError bounds Slack's error string in a wrapped error.
	maxProviderError = 100
)

var (
	// ErrUnexpectedStatus is returned when Slack responds with a status other than 200.
	ErrUnexpectedStatus = errors.New("unexpected status from slack")
	// ErrRefused is returned when Slack answers a call with ok false.
	ErrRefused = errors.New("slack refused the call")
	// ErrUserNotFound is returned by UsersInfo for a user id Slack does not know.
	ErrUserNotFound = errors.New("slack user not found")
)

// Client is a typed Slack Web API client. Every call takes its URL: the
// endpoints are declared per integration.
type Client struct {
	*httpclient.Base
}

// NewClient constructs a Slack client for the endpoints an Integration in
// namespace declares. pins are the Integration's verified Service addresses. It checks the address of every connection and holds
// none, so one is built per call.
func NewClient(logger logging.Logger, namespace string, pins map[string]string) *Client {
	return &Client{Base: httpclient.NewForDeclaredEndpoint(tracerName, logger, clientTimeout, namespace, pins)}
}

// NewClientWith constructs a Slack client on base. Tests use it to reach a
// local server.
func NewClientWith(base *httpclient.Base) *Client {
	return &Client{Base: base}
}

// result is the envelope every Slack answer carries.
type result struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

// SignedInUser is the account behind a Sign in with Slack token.
type SignedInUser struct {
	result
	UserID string `json:"https://slack.com/user_id"`
	TeamID string `json:"https://slack.com/team_id"`
	Name   string `json:"name"`
}

// User is one workspace member as users.info reports it.
type User struct {
	ID               string `json:"id"`
	TeamID           string `json:"team_id"`
	Name             string `json:"name"`
	RealName         string `json:"real_name"`
	Deleted          bool   `json:"deleted"`
	IsBot            bool   `json:"is_bot"`
	IsEmailConfirmed bool   `json:"is_email_confirmed"`
	Profile          struct {
		Email       string `json:"email"`
		DisplayName string `json:"display_name"`
	} `json:"profile"`
}

// OpenIDToken redeems a Sign in with Slack code at tokenURL (openid.connect.token)
// and returns the access token.
func (c *Client) OpenIDToken(ctx context.Context, tokenURL, clientID, clientSecret, code, redirectURI string) (string, error) {
	u, err := url.Parse(tokenURL)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%w: %q is not an absolute URL", httpclient.ErrBuildRequest, tokenURL)
	}
	form := url.Values{"client_id": {clientID}, "client_secret": {clientSecret}, "code": {code}, "redirect_uri": {redirectURI}}
	var out struct {
		result
		AccessToken string `json:"access_token"`
	}
	if err := c.call(ctx, http.MethodPost, u.Scheme+"://"+u.Host, u.Path, "", form, &out, &out.result); err != nil {
		return "", err
	}
	return out.AccessToken, nil
}

// OpenIDUserInfo reads the signed-in account (openid.connect.userInfo) with the
// token OpenIDToken returned.
func (c *Client) OpenIDUserInfo(ctx context.Context, apiURL, accessToken string) (SignedInUser, error) {
	var out SignedInUser
	err := c.call(ctx, http.MethodGet, strings.TrimRight(apiURL, "/"), "/openid.connect.userInfo", accessToken, nil, &out, &out.result)
	return out, err
}

// UsersInfo reads one user (users.info) with the workspace's bot token.
func (c *Client) UsersInfo(ctx context.Context, apiURL, botToken, userID string) (User, error) {
	var out struct {
		result
		User User `json:"user"`
	}
	err := c.call(ctx, http.MethodGet, strings.TrimRight(apiURL, "/"), "/users.info", botToken, url.Values{"user": {userID}}, &out, &out.result)
	if err != nil && out.Error == "user_not_found" {
		return User{}, fmt.Errorf("%w: %w", ErrUserNotFound, err)
	}
	return out.User, err
}

// call sends one Web API request and decodes the answer into dest. A POST
// sends args as a form, and a GET sends them as the query. res is the envelope
// inside dest, and ok false becomes ErrRefused.
func (c *Client) call(ctx context.Context, method, baseURL, path, bearer string, args url.Values, dest any, res *result) error {
	req := httpclient.Request{Method: method, BaseURL: baseURL, Path: path, Header: http.Header{}}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Body = strings.NewReader(args.Encode())
	} else {
		req.Query = args
	}
	_, span, resp, err := c.Do(ctx, req)
	defer span.End()
	if err != nil {
		return fmt.Errorf("slack %s call: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		// The body is left unread: an endpoint that echoes the form would put
		// the client secret in the span and the log.
		return fmt.Errorf("%w: status %d", c.RecordError(span, ErrUnexpectedStatus), resp.StatusCode)
	}
	resp.Body = http.MaxBytesReader(nil, resp.Body, maxBody)
	if err := c.DecodeJSON(span, resp, dest); err != nil {
		return err
	}
	if !res.OK {
		return fmt.Errorf("%w: %s", c.RecordError(span, ErrRefused), res.Error[:min(len(res.Error), maxProviderError)])
	}
	return nil
}
