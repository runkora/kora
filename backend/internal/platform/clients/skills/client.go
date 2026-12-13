// Package skills is the typed client for skills-service's internal bundle
// routes. kora-agents calls them as its SYSTEM identity.
//
// See docs/adr/2026-11-26-skill-bundles.md, Decisions 3 and 5.
package skills

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"time"

	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const tracerName = "github.com/runkora/kora/backend/internal/platform/clients/skills"

var (
	// ErrUnexpectedStatus is a response skills-service did not answer with 200.
	ErrUnexpectedStatus = errors.New("unexpected status from skills-service")
	// ErrBundleForbidden is a blob fetch refused because the agent may not use a bundle it names.
	ErrBundleForbidden     = errors.New("the agent may not use a skill bundle of the run")
	errBlobRequestTooLarge = errors.New("skill metadata exceeds the blob request limit")
	errToken               = errors.New("no token for skills-service")
)

// Client calls skills-service with the platform token token returns.
type Client struct {
	*httpclient.Base
	baseURL string
	token   func(context.Context) (string, error)
}

// requestTimeout bounds each call. It leaves a run's start attempt time to create the session after resolving.
const requestTimeout = 10 * time.Second

// NewClient calls baseURL with the platform token token returns. A client
// with a nil token sends no credential and may call FetchBlobs only, from an
// agent pod whose identity-proxy adds the agent's token; ResolveRunSkills and
// BundleSlugs need a token.
func NewClient(baseURL string, token func(context.Context) (string, error), logger logging.Logger) *Client {
	return &Client{Base: httpclient.New(tracerName, logger, requestTimeout), baseURL: baseURL, token: token}
}

// RunSkills is the skills a run starts with, by bundle and by skill. Error is
// set on a run's record when skills-service did not answer.
type RunSkills struct {
	Bundles []RunBundle `json:"bundles"`
	Skills  []RunSkill  `json:"skills"`
	Error   string      `json:"error,omitempty"`
}

// RunBundle is one bundle of a run and the skills of it that resolved.
type RunBundle struct {
	Slug   string     `json:"slug"`
	Name   string     `json:"name"`
	Skills []SkillRef `json:"skills"`
}

// SkillRef names one skill by its Marketplace slug and folder path.
type SkillRef struct {
	Marketplace string `json:"marketplace"`
	Path        string `json:"path"`
}

// RunSkill is one skill of a run. Files is its manifest. Error is set, and
// Files empty, for a skill not delivered. On a run's record Files is dropped
// and Digest names the manifest.
type RunSkill struct {
	Marketplace string      `json:"marketplace"`
	Path        string      `json:"path"`
	Name        string      `json:"name,omitempty"`
	Commit      string      `json:"commit,omitempty"`
	Bundles     []string    `json:"bundles"`
	Files       []SkillFile `json:"files,omitempty"`
	Digest      string      `json:"digest,omitempty"`
	Error       string      `json:"error,omitempty"`
}

// SkillFile is one file of a skill's manifest: its path in the skill folder,
// size, mode and Git blob SHA.
type SkillFile struct {
	Path       string `json:"path"`
	Size       int64  `json:"size"`
	SHA        string `json:"sha"`
	Executable bool   `json:"executable,omitempty"`
}

// The service applies both limits to each request, including cache hits.
const (
	MaxBlobSkills = 500
	MaxBlobsBody  = 1 << 20
)

// BlobsRequest names the bundles a run starts with and the files wanted of
// each of their skills by blob SHA, at the commit and folder its manifest was
// resolved at.
type BlobsRequest struct {
	Bundles []string    `json:"bundles"`
	Skills  []BlobSkill `json:"skills"`
}

// BlobSkill names the files wanted of one skill.
type BlobSkill struct {
	Marketplace string   `json:"marketplace"`
	Commit      string   `json:"commit"`
	Path        string   `json:"path"`
	SHAs        []string `json:"shas"`
}

// FetchBlobs returns the content of each blob req names, by SHA, for run
// runID. A client without a token sends no credential: on an agent pod the
// identity-proxy adds the agent's, and the run's delegation for the
// /run/{run_id} path. A bundle the agent may not use is ErrBundleForbidden.
func (c *Client) FetchBlobs(ctx context.Context, runID string, req BlobsRequest) (map[string]string, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("encode blobs request: %w", err)
	}
	if len(req.Skills) > MaxBlobSkills || len(body) > MaxBlobsBody {
		return c.fetchSplit(ctx, runID, req)
	}
	header := http.Header{"Content-Type": {"application/json"}}
	if c.token != nil {
		tok, tokenErr := c.token(ctx)
		if tokenErr != nil {
			return nil, fmt.Errorf("%w: %w", errToken, tokenErr)
		}
		header.Set("Authorization", "Bearer "+tok)
	}
	_, span, resp, err := c.Do(ctx, httpclient.Request{
		Method: http.MethodPost, BaseURL: c.baseURL, Path: "/run/" + url.PathEscape(runID) + "/internal/v1/blobs", Body: bytes.NewReader(body), Header: header,
	})
	defer span.End()
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden:
		return nil, c.HandleErrorResponse(span, resp, ErrBundleForbidden)
	default:
		return nil, c.HandleErrorResponse(span, resp, ErrUnexpectedStatus)
	}
	var out struct {
		Blobs map[string]string `json:"blobs"`
	}
	if err := c.DecodeJSON(span, resp, &out); err != nil {
		return nil, err
	}
	return out.Blobs, nil
}

// fetchSplit keeps every bundle on both requests for the policy check.
// Even one skill can exceed the body limit when filesPerSkill is unlimited.
func (c *Client) fetchSplit(ctx context.Context, runID string, req BlobsRequest) (map[string]string, error) {
	left, right := req, req
	switch {
	case len(req.Skills) > 1:
		mid := len(req.Skills) / 2
		left.Skills, right.Skills = req.Skills[:mid], req.Skills[mid:]
	case len(req.Skills) == 1 && len(req.Skills[0].SHAs) > 1:
		a, b := req.Skills[0], req.Skills[0]
		mid := len(a.SHAs) / 2
		a.SHAs, b.SHAs = a.SHAs[:mid], b.SHAs[mid:]
		left.Skills, right.Skills = []BlobSkill{a}, []BlobSkill{b}
	default:
		return nil, errBlobRequestTooLarge
	}
	first, err := c.FetchBlobs(ctx, runID, left)
	if err != nil {
		return nil, err
	}
	second, err := c.FetchBlobs(ctx, runID, right)
	if err != nil {
		return nil, err
	}
	if first == nil {
		return second, nil
	}
	maps.Copy(first, second)
	return first, nil
}

// ResolveRunSkills resolves a run's bundles to their skills and manifests.
func (c *Client) ResolveRunSkills(ctx context.Context, tenantID string, bundles []string) (RunSkills, error) {
	tok, err := c.token(ctx)
	if err != nil {
		return RunSkills{}, fmt.Errorf("%w: %w", errToken, err)
	}
	body, err := c.EncodeJSON(map[string]any{"tenant_id": tenantID, "bundles": bundles})
	if err != nil {
		return RunSkills{}, fmt.Errorf("encode run skills request: %w", err)
	}
	_, span, resp, err := c.Do(ctx, httpclient.Request{
		Method: http.MethodPost, BaseURL: c.baseURL, Path: "/internal/v1/runs/skills", Body: body,
		Header: http.Header{"Authorization": {"Bearer " + tok}, "Content-Type": {"application/json"}},
	})
	defer span.End()
	if err != nil {
		return RunSkills{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return RunSkills{}, c.HandleErrorResponse(span, resp, ErrUnexpectedStatus)
	}
	var out RunSkills
	if err := c.DecodeJSON(span, resp, &out); err != nil {
		return RunSkills{}, err
	}
	return out, nil
}

// BundleSlugs returns the slugs of the tenant's skill bundles.
func (c *Client) BundleSlugs(ctx context.Context, tenantID string) ([]string, error) {
	tok, err := c.token(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errToken, err)
	}
	_, span, resp, err := c.Do(ctx, httpclient.Request{
		Method: http.MethodGet, BaseURL: c.baseURL, Path: "/internal/v1/bundles",
		Query:  url.Values{"tenant": {tenantID}},
		Header: http.Header{"Authorization": {"Bearer " + tok}},
	})
	defer span.End()
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, c.HandleErrorResponse(span, resp, ErrUnexpectedStatus)
	}
	var out struct {
		Bundles []string `json:"bundles"`
	}
	if err := c.DecodeJSON(span, resp, &out); err != nil {
		return nil, err
	}
	return out.Bundles, nil
}
