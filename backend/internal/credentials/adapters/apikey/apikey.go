// Package apikey implements the credential adapter for a connection whose
// credential is a static, admin-supplied secret that the upstream expects in
// one or more custom request headers, for example the GitHub Packages npm
// registry (Authorization: Bearer <token>) or an API that wants x-api-key. The
// egress gateway calls Mint to read the secret from the mounted Secret and
// inject the headers on the re-originated leg; the sandbox only ever holds a
// placeholder.
//
// Authorization is coarse: GET and HEAD are "read", POST, PUT, PATCH and
// DELETE are "write". On a connection that sets gitBasicUser, a git smart-HTTP
// fetch is "read" and a push is "write". There is no other path
// categorization and no qualifier. See
// docs/adr/2026-11-11-apikey-connection-adapter.md.
//
// Rotation is a Secret update, picked up on the next resolve, as for
// k8sbearer.
package apikey

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	pathpkg "path"
	"strings"

	"github.com/runkora/kora/backend/internal/credentials"
	platformconns "github.com/runkora/kora/backend/internal/platform/connections"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// Action constants returned by Classify, sourced from the shared adapter
// metadata table so the classifier and the published vocabulary cannot drift.
const (
	ActionRead  = platformconns.ActionAPIKeyRead
	ActionWrite = platformconns.ActionAPIKeyWrite
)

// ErrEmptySecret is returned by Mint when the mounted secret is blank.
var ErrEmptySecret = errors.New("apikey secret is empty")

// Adapter resolves the static secret mounted for an apikey connection.
// Adapter implements credentials.Adapter.
type Adapter struct {
	secrets credentials.SecretResolver
	logger  logging.Logger
}

// New constructs an Adapter backed by the given secret resolver.
func New(secrets credentials.SecretResolver, logger logging.Logger) *Adapter {
	return &Adapter{secrets: secrets, logger: logger}
}

// Type reports the adapter type served.
func (a *Adapter) Type() credentials.AdapterType { return credentials.AdapterAPIKey }

// Actions enumerates every action Classify can return, delegating to the
// shared metadata table.
func (a *Adapter) Actions() []credentials.ActionDeclaration {
	return credentials.DeclaredActions(platformconns.AdapterAPIKey)
}

// Open binds the adapter to one connection, parsing and validating conn.Config.
// Unknown keys are rejected to catch typos.
func (a *Adapter) Open(conn credentials.Connection) (credentials.Connector, error) {
	cfg, err := parseConfig(conn.Config)
	if err != nil {
		return nil, err
	}
	return &connector{adapter: a, conn: conn, headers: cfg.Headers, gitBasicUser: cfg.GitBasicUser}, nil
}

func parseConfig(raw json.RawMessage) (platformconns.APIKeyConfig, error) {
	cfg, err := platformconns.ParseAPIKeyConfig(raw)
	if err != nil {
		return platformconns.APIKeyConfig{}, fmt.Errorf("%w: %w", credentials.ErrInvalidConfig, err)
	}
	return cfg, nil
}

// connector serves one apikey connection.
type connector struct {
	adapter      *Adapter
	conn         credentials.Connection
	headers      []platformconns.APIKeyHeader
	gitBasicUser string
}

// Classify maps a request by its HTTP method. On a connection with
// gitBasicUser, a git smart-HTTP fetch is read and a push is write. Anything else, including
// OPTIONS and protocol upgrades, is unsupported.
func (c *connector) Classify(req *http.Request) (credentials.Classification, error) {
	if req == nil {
		return credentials.Classification{}, credentials.ErrUnsupportedAction
	}
	if isUpgradeRequest(req) {
		return credentials.Classification{}, credentials.ErrUnsupportedAction
	}
	if c.gitBasicUser != "" {
		if action, ok := gitAction(req); ok {
			return credentials.Classification{Action: action, Git: true}, nil
		}
	}
	switch strings.ToUpper(req.Method) {
	case http.MethodGet, http.MethodHead:
		return credentials.Classification{Action: ActionRead}, nil
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return credentials.Classification{Action: ActionWrite}, nil
	default:
		return credentials.Classification{}, credentials.ErrUnsupportedAction
	}
}

// gitAction classifies the git smart-HTTP requests of a connection that opts
// in with gitBasicUser: ref discovery and the pack exchange of a fetch
// (git-upload-pack) and of a push (git-receive-pack). A fetch POST is read
// only with git's request content type and no query. Only a canonical path
// with no percent-encoding is git, so a path under /api/ cannot pass as one
// through //, dot segments or encoding. ok is false for any other request,
// which the method rule takes.
func gitAction(req *http.Request) (action string, ok bool) {
	path := req.URL.EscapedPath()
	if path != pathpkg.Clean(path) || strings.Contains(path, "%") || strings.HasPrefix(strings.ToLower(path), "/api/") {
		return "", false
	}
	service := ""
	switch {
	case req.Method == http.MethodGet && strings.HasSuffix(path, "/info/refs"):
		service = req.URL.Query().Get("service")
	case req.Method == http.MethodPost && strings.HasSuffix(path, "/git-upload-pack") && req.URL.RawQuery == "" &&
		req.Header.Get("Content-Type") == "application/x-git-upload-pack-request":
		service = "git-upload-pack"
	case req.Method == http.MethodPost && strings.HasSuffix(path, "/git-receive-pack"):
		service = "git-receive-pack"
	}
	switch service {
	case "git-upload-pack":
		return ActionRead, true
	case "git-receive-pack":
		return ActionWrite, true
	}
	return "", false
}

// isUpgradeRequest reports whether req asks the server to switch protocols.
func isUpgradeRequest(req *http.Request) bool {
	if req.Header.Get("Upgrade") == "" {
		return false
	}
	for part := range strings.SplitSeq(req.Header.Get("Connection"), ",") {
		if strings.EqualFold(strings.TrimSpace(part), "upgrade") {
			return true
		}
	}
	return false
}

// Mint reads the static secret from the mounted Secret and returns one header
// per configured entry, each prefix + secret. A git request on a connection
// with gitBasicUser gets only HTTP Basic with the secret as the password.
// ExpiresAt is left zero: the secret is static. The secret is never logged.
func (c *connector) Mint(ctx context.Context, id credentials.CallerIdentity) (credentials.Credential, error) {
	token, err := c.secret(ctx)
	if err != nil {
		return credentials.Credential{}, err
	}

	c.adapter.logger.Debug(ctx, "resolved apikey credential",
		logging.Field{Key: "connection", Value: c.conn.Name},
		logging.Field{Key: "tenant_id", Value: id.TenantID},
		logging.Field{Key: "run_id", Value: id.RunID},
	)

	if id.Git && c.gitBasicUser != "" {
		basic := base64.StdEncoding.EncodeToString([]byte(c.gitBasicUser + ":" + token))
		return credentials.Credential{Token: token, Headers: []credentials.HeaderValue{{Name: "Authorization", Value: "Basic " + basic}}}, nil
	}
	headers := make([]credentials.HeaderValue, 0, len(c.headers))
	for _, h := range c.headers {
		headers = append(headers, credentials.HeaderValue{Name: h.Name, Value: h.Prefix + token})
	}
	return credentials.Credential{Token: token, Headers: headers}, nil
}

// MintStandalone returns the static secret for the egress gateway's internal
// mint endpoint, which serves only a connection an Integration projects.
func (c *connector) MintStandalone(ctx context.Context) (credentials.Credential, error) {
	token, err := c.secret(ctx)
	if err != nil {
		return credentials.Credential{}, err
	}
	return credentials.Credential{Token: token}, nil
}

// secret reads the mounted secret and refuses a blank one.
func (c *connector) secret(ctx context.Context) (string, error) {
	tok, err := c.adapter.secrets.Resolve(ctx, c.conn.SecretRef)
	if err != nil {
		return "", fmt.Errorf("resolve apikey secret: %w", err)
	}
	token := strings.TrimSpace(string(tok))
	if token == "" {
		return "", ErrEmptySecret
	}
	return token, nil
}
