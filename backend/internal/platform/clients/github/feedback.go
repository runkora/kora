package github

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// NewDeclaredClient is NewClient over httpClient, the address-checked client
// the caller built for the integration's API base URL.
func NewDeclaredClient(baseURL string, httpClient *http.Client, logger logging.Logger) *Client {
	return &Client{
		Base:    httpclient.NewForDeclaredClient(tracerName, logger, httpClient),
		baseURL: strings.TrimRight(baseURL, "/"),
	}
}

// CheckRun is the writable part of a check run. Conclusion is set only with
// status completed.
type CheckRun struct {
	Name       string           `json:"name,omitempty"`
	HeadSHA    string           `json:"head_sha,omitempty"`
	Status     string           `json:"status"`
	Conclusion string           `json:"conclusion,omitempty"`
	DetailsURL string           `json:"details_url,omitempty"`
	ExternalID string           `json:"external_id,omitempty"`
	Output     *CheckRunOutput  `json:"output,omitempty"`
	Actions    []CheckRunAction `json:"actions"`
}

// CheckRunOutput is the title and summary GitHub shows on a check run.
type CheckRunOutput struct {
	Title   string `json:"title"`
	Summary string `json:"summary"`
}

// CheckRunAction is a button on a check run.
type CheckRunAction struct {
	Label       string `json:"label"`
	Description string `json:"description"`
	Identifier  string `json:"identifier"`
}

// CreateCheckRun creates a check run and returns its id and its check suite's id.
func (c *Client) CreateCheckRun(ctx context.Context, token, owner, repo string, run CheckRun) (id, suite int64, err error) {
	var out struct {
		ID         int64 `json:"id"`
		CheckSuite struct {
			ID int64 `json:"id"`
		} `json:"check_suite"`
	}
	err = c.write(ctx, token, http.MethodPost, "/repos/{owner}/{repo}/check-runs", []string{owner, repo}, run, &out)
	return out.ID, out.CheckSuite.ID, err
}

// UpdateCheckRun updates the check run with id.
func (c *Client) UpdateCheckRun(ctx context.Context, token, owner, repo string, id int64, run CheckRun) error {
	return c.write(ctx, token, http.MethodPatch, "/repos/{owner}/{repo}/check-runs/{id}",
		[]string{owner, repo, strconv.FormatInt(id, 10)}, run, nil)
}

// The items a reaction can be on, as the path under a repository.
const (
	ReactionOnIssue         = "/issues/{id}/reactions"
	ReactionOnIssueComment  = "/issues/comments/{id}/reactions"
	ReactionOnReviewComment = "/pulls/comments/{id}/reactions"
)

// CreateReaction adds content to the item at on, one of the ReactionOn paths,
// with id the issue number or comment id, and returns the reaction's id.
func (c *Client) CreateReaction(ctx context.Context, token, owner, repo, on, id, content string) (int64, error) {
	var out struct {
		ID int64 `json:"id"`
	}
	err := c.write(ctx, token, http.MethodPost, "/repos/{owner}/{repo}"+on, []string{owner, repo, id},
		map[string]string{"content": content}, &out)
	return out.ID, err
}

// DeleteReaction removes the reaction with reactionID from the item at on.
func (c *Client) DeleteReaction(ctx context.Context, token, owner, repo, on, id, reactionID string) error {
	return c.write(ctx, token, http.MethodDelete, "/repos/{owner}/{repo}"+on+"/{reaction}",
		[]string{owner, repo, id, reactionID}, nil, nil)
}

// write sends body and decodes a 2xx answer into out when out is set. A
// failed status matches the statusError classes, and one with a Retry-After
// header is an integrations.RetryAfterError.
func (c *Client) write(ctx context.Context, token, method, path string, params []string, body, out any) error {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	header.Set("Accept", acceptHeader)
	req := httpclient.Request{Method: method, BaseURL: c.baseURL, Path: path, Params: params, Header: header}
	if body != nil {
		payload, err := c.EncodeJSON(body)
		if err != nil {
			return fmt.Errorf("encode %s %s: %w", method, path, err)
		}
		header.Set("Content-Type", "application/json")
		req.Body = payload
	}

	_, span, resp, err := c.Do(ctx, req)
	defer span.End()
	if err != nil {
		return transportError(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		err = statusError(resp, c.HandleErrorResponse(span, resp, ErrUnexpectedStatus), http.StatusNotFound)
		if secs, convErr := strconv.Atoi(resp.Header.Get("Retry-After")); convErr == nil && secs > 0 {
			err = &integrations.RetryAfterError{After: time.Duration(secs) * time.Second, Err: err}
		}
		return err
	}
	if out == nil {
		return nil
	}
	return c.DecodeJSON(span, resp, out)
}
