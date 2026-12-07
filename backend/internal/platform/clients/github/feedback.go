package github

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
)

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

// CheckRunRef is a check run's id and external id.
type CheckRunRef struct {
	ID         int64  `json:"id"`
	ExternalID string `json:"external_id"`
}

// CreateCheckRun creates a check run.
func (c *Client) CreateCheckRun(ctx context.Context, token, owner, repo string, run CheckRun) (CheckRunRef, error) {
	var out CheckRunRef
	err := c.send(ctx, token, http.MethodPost, "/repos/{owner}/{repo}/check-runs", []string{owner, repo}, nil, run, &out)
	return out, err
}

// UpdateCheckRun updates the check run with id.
func (c *Client) UpdateCheckRun(ctx context.Context, token, owner, repo string, id int64, run CheckRun) error {
	return c.send(ctx, token, http.MethodPatch, "/repos/{owner}/{repo}/check-runs/{id}",
		[]string{owner, repo, strconv.FormatInt(id, 10)}, nil, run, nil)
}

// ListCheckRuns returns the check runs of the App appID named name on the commit sha.
func (c *Client) ListCheckRuns(ctx context.Context, token, owner, repo, sha, name, appID string) ([]CheckRunRef, error) {
	var out struct {
		CheckRuns []CheckRunRef `json:"check_runs"`
	}
	query := url.Values{"check_name": {name}, "app_id": {appID}, "filter": {"all"}, "per_page": {"100"}}
	err := c.send(ctx, token, http.MethodGet, "/repos/{owner}/{repo}/commits/{sha}/check-runs", []string{owner, repo, sha}, query, nil, &out)
	return out.CheckRuns, err
}

// The items a reaction can be on, as the path under a repository.
const (
	ReactionOnIssue         = "/issues/{id}/reactions"
	ReactionOnIssueComment  = "/issues/comments/{id}/reactions"
	ReactionOnReviewComment = "/pulls/comments/{id}/reactions"
)

// Reaction is a reaction on an item and the account that added it.
type Reaction struct {
	ID      int64  `json:"id"`
	Content string `json:"content"`
	User    struct {
		ID int64 `json:"id"`
	} `json:"user"`
}

// CreateReaction adds content to the item at on (a ReactionOn path) and returns
// the reaction, the existing one when the App already reacted with content.
func (c *Client) CreateReaction(ctx context.Context, token, owner, repo, on, id, content string) (Reaction, error) {
	var out Reaction
	err := c.send(ctx, token, http.MethodPost, "/repos/{owner}/{repo}"+on, []string{owner, repo, id}, nil,
		map[string]string{"content": content}, &out)
	return out, err
}

// ListReactions returns up to 100 reactions on the item at on.
func (c *Client) ListReactions(ctx context.Context, token, owner, repo, on, id string) ([]Reaction, error) {
	var out []Reaction
	err := c.send(ctx, token, http.MethodGet, "/repos/{owner}/{repo}"+on, []string{owner, repo, id}, url.Values{"per_page": {"100"}}, nil, &out)
	return out, err
}

// DeleteReaction removes the reaction with reactionID from the item at on.
func (c *Client) DeleteReaction(ctx context.Context, token, owner, repo, on, id, reactionID string) error {
	return c.send(ctx, token, http.MethodDelete, "/repos/{owner}/{repo}"+on+"/{reaction}",
		[]string{owner, repo, id, reactionID}, nil, nil, nil)
}

// send makes one call with body and decodes a 2xx answer into out when out
// is set. A failed status matches the statusError classes.
func (c *Client) send(ctx context.Context, token, method, path string, params []string, query url.Values, body, out any) error {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	header.Set("Accept", acceptHeader)
	req := httpclient.Request{Method: method, BaseURL: c.baseURL, Path: path, Params: params, Query: query, Header: header}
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
		return statusError(resp, c.HandleErrorResponse(span, resp, ErrUnexpectedStatus), http.StatusNotFound)
	}
	if out == nil {
		return nil
	}
	return c.DecodeJSON(span, resp, out)
}
