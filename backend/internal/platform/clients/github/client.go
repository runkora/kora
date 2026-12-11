// Package github provides a typed HTTP client for the GitHub REST API, limited
// to the operations the credential broker and skills-service need: minting
// installation tokens and reading repository trees and files.
//
// It embeds httpclient.Base so every call gets a named OTel client span, W3C
// trace propagation, and structured logging without per-call boilerplate.
// Feature code must never construct a raw http.Client; it depends on this client
// (or the githubAPI interface in the credentials package) instead.
package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const (
	tracerName    = "github.com/runkora/kora/backend/internal/platform/clients/github"
	clientTimeout = 10 * time.Second

	// DefaultBaseURL is GitHub.com's REST API root. GitHub Enterprise Server
	// installations use a different host, configured per connection.
	DefaultBaseURL = "https://api.github.com"

	acceptHeader = "application/vnd.github+json"
)

// Sentinel errors. Callers may test for these with errors.Is to branch on
// failure category without string matching.
var (
	// ErrUnexpectedStatus is returned when GitHub responds with a status the
	// call does not expect.
	ErrUnexpectedStatus = errors.New("unexpected status from github")

	// ErrMissingToken is returned when GitHub's response decodes successfully but
	// carries an empty token.
	ErrMissingToken = errors.New("github installation token response missing token")

	// ErrInstallationPermissions is returned when GitHub rejects a token-mint
	// request (HTTP 422) because the requested permission level exceeds what the
	// App installation actually holds. This is an upstream authority decision —
	// the App is the ceiling — not a kora-internal error, so callers map it to
	// a client-facing forbidden rather than a 500. See
	// docs/adr/2026-07-22-github-connection-category-scoped-actions.md.
	ErrInstallationPermissions = errors.New("github installation lacks the requested permission level")

	// ErrTreeTruncated is returned when GitHub marks a Trees API response
	// truncated, or the response is over maxTreeBytes. A partial tree cannot
	// be filtered safely.
	ErrTreeTruncated = errors.New("github tree response was truncated")

	// ErrUnavailable is returned by CreateInstallationToken, ResolveRef, GetTree,
	// GetBlob and GetTarball when GitHub cannot serve the call for now: a timeout or
	// network failure, a 5xx status, or a rate limit. For a status failure, the
	// error also matches ErrUnexpectedStatus.
	ErrUnavailable = errors.New("github is unavailable or rate-limited")

	// ErrUnauthorized is returned for a 401, or a 403 that is not a rate limit:
	// GitHub refuses the token.
	ErrUnauthorized = errors.New("github refused the credential")

	// ErrRateLimited is returned, together with ErrUnavailable, when GitHub
	// rate-limits the call. Retrying at once does not help.
	ErrRateLimited = errors.New("github rate limit")

	// ErrNotFound is returned by ResolveRef, GetTree, GetBlob and GetTarball when the
	// repository, ref or file does not exist or the token cannot see it.
	ErrNotFound = errors.New("github repository, ref or file not found")

	// ErrTooLarge is returned by GetBlob for a blob over its byte limit.
	ErrTooLarge = errors.New("github file is over the size limit")

	// ErrArchive is returned by GetTarball when the archive could not be read.
	ErrArchive = errors.New("github archive could not be read")

	// ErrBadCommit is returned when GitHub resolves a ref to something that is
	// not a commit SHA.
	ErrBadCommit = errors.New("github ref did not resolve to a commit SHA")

	// ErrNotModified is returned by ResolveRef and GetTree when GitHub answers
	// 304 to the ETag sent: the caller's copy is current.
	ErrNotModified = errors.New("github resource not modified")
)

// StatusError is the error of a call that GitHub answered with a non-2xx status.
// Only the errors of the feedback writes in feedback.go (send) match it with errors.As.
type StatusError struct {
	Code int
	Err  error
}

func (e *StatusError) Error() string { return e.Err.Error() }
func (e *StatusError) Unwrap() error { return e.Err }

// HTTPStatus is the status GitHub answered with.
func (e *StatusError) HTTPStatus() int { return e.Code }

// InstallationTokenRequest optionally scopes an installation token to a subset
// of repositories and/or permissions. Empty fields request the installation's
// full configured access.
type InstallationTokenRequest struct {
	Repositories []string          `json:"repositories,omitempty"`
	Permissions  map[string]string `json:"permissions,omitempty"`
}

// InstallationToken is GitHub's response to a token-creation request. The token
// is short-lived (one hour) and scoped to the requested repositories and
// permissions.
type InstallationToken struct {
	Token               string            `json:"token"`
	ExpiresAt           time.Time         `json:"expires_at"`
	Permissions         map[string]string `json:"permissions"`
	RepositorySelection string            `json:"repository_selection"`
}

// TreeEntry is one node of a recursive Git Trees API response. Type is "blob"
// for a file or symbolic link and "tree" for a directory. Size is set for
// blobs. SHA is the Git object ID, the same for the same content at any commit.
type TreeEntry struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
	Type string `json:"type"`
	Size int64  `json:"size"`
	SHA  string `json:"sha"`
}

// SymlinkMode is the tree mode of a symbolic link. Its size is the length of
// the link path and the contents API returns the target.
const SymlinkMode = "120000"

// ExecutableMode is the tree mode of an executable file.
const ExecutableMode = "100755"

// maxTreeBytes bounds a tree response. A larger tree returns ErrTreeTruncated.
const maxTreeBytes = 16 << 20

// treeResponse is the wire shape of GET /repos/{org}/{repo}/git/trees/{ref}?recursive=1.
type treeResponse struct {
	Tree      []TreeEntry `json:"tree"`
	Truncated bool        `json:"truncated"`
}

// Client is a typed GitHub REST API client.
type Client struct {
	*httpclient.Base
	// archives streams tarballs with no whole-call timeout, since
	// http.Client.Timeout covers the body read; the caller's context bounds it.
	archives *httpclient.Base
	baseURL  string
}

// NewClient constructs a GitHub client targeting baseURL. Pass DefaultBaseURL
// (or an empty string) for GitHub.com.
func NewClient(baseURL string, logger logging.Logger) *Client {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	return &Client{
		Base:     httpclient.New(tracerName, logger, clientTimeout),
		archives: httpclient.New(tracerName, logger, 0),
		baseURL:  strings.TrimRight(baseURL, "/"),
	}
}

// NewEndpointClient is NewClient for an Integration's declared API base URL.
// namespace and pins are the Integration's. Each connection is checked on the
// address it resolves to, and a redirect to another host is refused.
func NewEndpointClient(baseURL, namespace string, pins map[string]string, logger logging.Logger) *Client {
	return &Client{
		Base:     httpclient.NewForDeclaredEndpoint(tracerName, logger, clientTimeout, namespace, pins),
		archives: httpclient.NewForDeclaredEndpoint(tracerName, logger, 0, namespace, pins),
		baseURL:  strings.TrimRight(baseURL, "/"),
	}
}

// CreateInstallationToken exchanges a GitHub App JWT for a short-lived
// installation access token, optionally scoped by body. appJWT must be a
// freshly-signed App JWT (RS256, at most 10 minutes TTL). GitHub returns 201
// Created on success.
// Returns an error that matches ErrUnavailable when GitHub is down or
// rate-limits the call.
func (c *Client) CreateInstallationToken(
	ctx context.Context,
	appJWT string,
	installationID int64,
	body InstallationTokenRequest,
) (InstallationToken, error) {
	payload, err := c.EncodeJSON(body)
	if err != nil {
		return InstallationToken{}, fmt.Errorf("encode installation token request: %w", err)
	}
	header := http.Header{}
	header.Set("Authorization", "Bearer "+appJWT)
	header.Set("Accept", acceptHeader)
	header.Set("Content-Type", "application/json")

	_, span, resp, err := c.Do(ctx, httpclient.Request{
		Method: http.MethodPost, BaseURL: c.baseURL, Path: "/app/installations/{installationID}/access_tokens",
		Params: []string{strconv.FormatInt(installationID, 10)}, Header: header, Body: payload,
	})
	defer span.End()
	if err != nil {
		return InstallationToken{}, transportError(ctx, fmt.Errorf("installation token call: %w", err))
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusCreated {
		// 422 on a token mint means the requested permissions exceed the
		// installation's own grant — an upstream ceiling, not a transport
		// failure. Surface it as its own sentinel so the broker can map it to a
		// forbidden instead of a 500.
		sentinel := ErrUnexpectedStatus
		if resp.StatusCode == http.StatusUnprocessableEntity {
			sentinel = ErrInstallationPermissions
		}
		return InstallationToken{}, statusError(resp, c.HandleErrorResponse(span, resp, sentinel))
	}

	var tok InstallationToken
	if err = c.DecodeJSON(span, resp, &tok); err != nil {
		return InstallationToken{}, err
	}
	if tok.Token == "" {
		return InstallationToken{}, c.RecordError(span, ErrMissingToken)
	}
	return tok, nil
}

// listRepositoriesPageSize is GitHub's maximum per_page for the
// installation-repositories listing.
const listRepositoriesPageSize = 100

// listRepositoriesMaxPages bounds the enumeration to a picker-sized result set;
// installations larger than this are truncated (the attachment UI permits
// manual entry beyond the enumerated set).
const listRepositoriesMaxPages = 5

// installationRepositoriesResponse is the wire shape of
// GET /installation/repositories.
type installationRepositoriesResponse struct {
	TotalCount   int `json:"total_count"`
	Repositories []struct {
		Name string `json:"name"`
	} `json:"repositories"`
}

// ListInstallationRepositories enumerates the repository names the
// installation token can reach, for the connector attachment picker.
// installationToken must be a live installation access token (metadata read
// suffices). Results are bare repository names — the installation fixes the
// owner — truncated at listRepositoriesMaxPages pages.
func (c *Client) ListInstallationRepositories(ctx context.Context, installationToken string) ([]string, error) {
	names := make([]string, 0, listRepositoriesPageSize)
	for page := 1; page <= listRepositoriesMaxPages; page++ {
		header := http.Header{}
		header.Set("Authorization", "Bearer "+installationToken)
		header.Set("Accept", acceptHeader)

		_, span, resp, err := c.Do(ctx, httpclient.Request{
			Method: http.MethodGet, BaseURL: c.baseURL, Path: "/installation/repositories", Header: header,
			Query: url.Values{"per_page": {strconv.Itoa(listRepositoriesPageSize)}, "page": {strconv.Itoa(page)}},
		})
		if err != nil {
			span.End()
			return nil, fmt.Errorf("installation repositories call: %w", err)
		}

		if resp.StatusCode != http.StatusOK {
			err = c.HandleErrorResponse(span, resp, ErrUnexpectedStatus)
			_ = resp.Body.Close()
			span.End()
			return nil, err
		}

		var body installationRepositoriesResponse
		err = c.DecodeJSON(span, resp, &body)
		_ = resp.Body.Close()
		span.End()
		if err != nil {
			return nil, err
		}
		for _, r := range body.Repositories {
			if r.Name != "" {
				names = append(names, strings.ToLower(r.Name))
			}
		}
		if len(body.Repositories) < listRepositoriesPageSize {
			break
		}
	}
	return names, nil
}

// installationResponse is the wire shape of GET /app/installations/{id}.
type installationResponse struct {
	Permissions map[string]string `json:"permissions"`
}

// GetInstallationPermissions fetches the App installation's current permission
// set from GitHub. appJWT must be a freshly-signed App JWT (RS256). The
// returned map is keyed by permission name (e.g. "contents", "pull_requests")
// with string level values ("read", "write"). It is used by the credential
// adapter to cap category permission sets with the installation's
// actual grants, avoiding GitHub 422 errors from ungranted permissions.
func (c *Client) GetInstallationPermissions(ctx context.Context, appJWT string, installationID int64) (map[string]string, error) {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+appJWT)
	header.Set("Accept", acceptHeader)

	_, span, resp, err := c.Do(ctx, httpclient.Request{
		Method: http.MethodGet, BaseURL: c.baseURL, Path: "/app/installations/{installationID}",
		Params: []string{strconv.FormatInt(installationID, 10)}, Header: header,
	})
	defer span.End()
	if err != nil {
		return nil, fmt.Errorf("get installation call: %w", err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, c.HandleErrorResponse(span, resp, ErrUnexpectedStatus)
	}

	var body installationResponse
	if err = c.DecodeJSON(span, resp, &body); err != nil {
		return nil, err
	}
	return body.Permissions, nil
}

// ResolveRef returns the commit SHA that ref (a branch, tag or commit SHA)
// points at, and the response's ETag. Pass "HEAD" for the default branch. A
// non-empty etag makes the read conditional, and returns ErrNotModified when
// it still matches.
func (c *Client) ResolveRef(ctx context.Context, token, owner, repo, ref, etag string) (string, string, error) {
	header := conditionalHeader(token, etag)
	header.Set("Accept", "application/vnd.github.sha")

	_, span, resp, err := c.Do(ctx, httpclient.Request{
		Method: http.MethodGet, BaseURL: c.baseURL, Path: "/repos/{owner}/{repo}/commits/{ref}",
		Params: []string{owner, repo, ref}, Header: header,
	})
	defer span.End()
	if err != nil {
		return "", "", transportError(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotModified {
		return "", "", ErrNotModified
	}
	// GitHub answers an unknown ref with 422 and an unknown repository with 404.
	if resp.StatusCode != http.StatusOK {
		return "", "", statusError(resp, c.HandleErrorResponse(span, resp, ErrUnexpectedStatus), http.StatusNotFound, http.StatusUnprocessableEntity)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64))
	if err != nil {
		return "", "", transportError(ctx, fmt.Errorf("read response body: %w", err))
	}
	sha := strings.TrimSpace(string(body))
	if !isCommitSHA(sha) {
		return "", "", c.RecordError(span, ErrBadCommit)
	}
	return sha, resp.Header.Get("ETag"), nil
}

// isCommitSHA reports whether s is a 40-character lowercase hex SHA.
func isCommitSHA(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// GetTree returns the recursive file tree at sha and the response's ETag. It
// returns ErrTreeTruncated when GitHub marks the response truncated. A
// non-empty etag makes the read conditional, and returns ErrNotModified when
// it still matches.
func (c *Client) GetTree(ctx context.Context, token, owner, repo, sha, etag string) ([]TreeEntry, string, error) {
	header := conditionalHeader(token, etag)
	header.Set("Accept", acceptHeader)

	_, span, resp, err := c.Do(ctx, httpclient.Request{
		Method: http.MethodGet, BaseURL: c.baseURL, Path: "/repos/{owner}/{repo}/git/trees/{sha}",
		Params: []string{owner, repo, sha}, Query: url.Values{"recursive": {"1"}}, Header: header,
	})
	defer span.End()
	if err != nil {
		return nil, "", transportError(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotModified {
		return nil, "", ErrNotModified
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", statusError(resp, c.HandleErrorResponse(span, resp, ErrUnexpectedStatus), http.StatusNotFound)
	}
	limited := &io.LimitedReader{R: resp.Body, N: maxTreeBytes}
	resp.Body = struct {
		io.Reader
		io.Closer
	}{limited, resp.Body}
	var body treeResponse
	if err := c.DecodeJSON(span, resp, &body); err != nil {
		if limited.N == 0 {
			return nil, "", c.RecordError(span, ErrTreeTruncated)
		}
		return nil, "", err
	}
	if body.Truncated {
		return nil, "", c.RecordError(span, ErrTreeTruncated)
	}
	return body.Tree, resp.Header.Get("ETag"), nil
}

// conditionalHeader authorizes a read and, with a non-empty etag, makes it
// conditional on that ETag.
func conditionalHeader(token, etag string) http.Header {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	if etag != "" {
		header.Set("If-None-Match", etag)
	}
	return header
}

// GetTarball streams the gzip-compressed archive of the repository at ref to
// read, following GitHub's redirect to the download. The archive is read within
// the call, bounded by ctx alone.
func (c *Client) GetTarball(ctx context.Context, token, owner, repo, ref string, read func(io.Reader) error) error {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	_, span, resp, err := c.archives.Do(ctx, httpclient.Request{
		Method: http.MethodGet, BaseURL: c.baseURL, Path: "/repos/{owner}/{repo}/tarball/{ref}",
		Params: []string{owner, repo, ref}, Header: header,
	})
	defer span.End()
	if err != nil {
		return transportError(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return statusError(resp, c.archives.HandleErrorResponse(span, resp, ErrUnexpectedStatus), http.StatusNotFound)
	}
	if err := read(resp.Body); err != nil {
		return fmt.Errorf("%w: %w", c.archives.RecordError(span, ErrArchive), err)
	}
	return nil
}

// GetBlob returns the content of the Git blob sha, reading at most maxBytes. A
// longer blob returns ErrTooLarge.
func (c *Client) GetBlob(ctx context.Context, token, owner, repo, sha string, maxBytes int64) ([]byte, error) {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	header.Set("Accept", "application/vnd.github.raw+json")

	_, span, resp, err := c.Do(ctx, httpclient.Request{
		Method: http.MethodGet, BaseURL: c.baseURL, Path: "/repos/{owner}/{repo}/git/blobs/{sha}",
		Params: []string{owner, repo, sha}, Header: header,
	})
	defer span.End()
	if err != nil {
		return nil, transportError(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, statusError(resp, c.HandleErrorResponse(span, resp, ErrUnexpectedStatus), http.StatusNotFound)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, transportError(ctx, fmt.Errorf("read response body: %w", err))
	}
	if int64(len(data)) > maxBytes {
		return nil, c.RecordError(span, ErrTooLarge)
	}
	return data, nil
}

// transportError wraps err in ErrUnavailable: the call got no complete
// response, so a later retry can succeed. A call that the caller canceled,
// or whose deadline passed, is not a GitHub outage and stays unwrapped.
func transportError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		// The caller stopped the call.
		return err
	}
	// A timeout or a network failure.
	return fmt.Errorf("%w: %w", ErrUnavailable, err)
}

// statusError wraps err, the error of a non-2xx response, in ErrUnavailable
// when the status shows an outage or a rate limit (a rate limit also wraps
// ErrRateLimited), in ErrUnauthorized for any other 401 or 403, and in
// ErrNotFound when the status is one of notFound. Any other status stays
// unwrapped.
func statusError(resp *http.Response, err error, notFound ...int) error {
	switch {
	case isRateLimited(resp, err):
		return fmt.Errorf("%w: %w: %w", ErrUnavailable, ErrRateLimited, err)
	case resp.StatusCode >= http.StatusInternalServerError:
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w: %w", ErrUnauthorized, err)
	case slices.Contains(notFound, resp.StatusCode):
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	return err
}

// isRateLimited reports whether a non-2xx response shows a GitHub rate limit:
// a 429, or a 403 with GitHub's signal (x-ratelimit-remaining 0, a
// retry-after header, or a "secondary rate limit" message). Any other 403 is,
// for example, lost access. err is the error of
// that response, its text holds the start of GitHub's error body. See
// https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api#exceeding-the-rate-limit
func isRateLimited(resp *http.Response, err error) bool {
	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		// A primary or secondary rate limit.
		return true
	case http.StatusForbidden:
		// A 403 is a rate limit only with GitHub's signal.
		return resp.Header.Get("X-RateLimit-Remaining") == "0" ||
			resp.Header.Get("Retry-After") != "" ||
			strings.Contains(strings.ToLower(err.Error()), "secondary rate limit")
	default:
		return false
	}
}
