package githubapp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/credentials"
	ghclient "github.com/runkora/kora/backend/internal/platform/clients/github"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// tokenServer plays the installation token endpoint and records each request body.
func tokenServer(t *testing.T, token string, bodies *[]ghclient.InstallationTokenRequest) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body ghclient.InstallationTokenRequest
		_ = json.NewDecoder(r.Body).Decode(&body)
		*bodies = append(*bodies, body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"token": token, "expires_at": "2026-06-06T13:00:00Z"})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func standaloneMint(t *testing.T, a *Adapter, conn credentials.Connection) credentials.Credential {
	t.Helper()
	minter, ok := open(t, a, conn).(credentials.StandaloneMinter)
	if !ok {
		t.Fatal("the github_app connector has no standalone mint")
	}
	cred, err := minter.MintStandalone(context.Background(), nil)
	if err != nil {
		t.Fatalf("MintStandalone: %v", err)
	}
	return cred
}

// The standalone token carries the connection's ceiling across every
// repository, and is cached.
func TestMintStandalone(t *testing.T) {
	var bodies []ghclient.InstallationTokenRequest
	srv := tokenServer(t, "ghs_standalone", &bodies)
	logger := logging.NewLoggerWithOutput(io.Discard)
	a := New(ghclient.NewClient(srv.URL, logger), stubSecrets{pem: testKeyPEM(t)}, logger)
	a.now = func() time.Time { return time.Date(2026, 6, 6, 12, 0, 0, 0, time.UTC) }
	ceiling := map[string]string{"contents": "write", "issues": "read"}
	conn := credentials.Connection{
		ID: "example|github", TenantID: "example", Name: "github", Adapter: credentials.AdapterGitHubApp, SecretRef: "ref",
		Config: mustConfig(t, config{AppID: "1", InstallationID: 42, Permissions: ceiling}),
	}

	cred := standaloneMint(t, a, conn)
	if cred.Token != "ghs_standalone" || cred.Header != "" || cred.ExpiresAt.IsZero() {
		t.Errorf("credential = %+v", cred)
	}
	if len(bodies) != 1 || len(bodies[0].Repositories) != 0 || len(bodies[0].Permissions) != 2 ||
		bodies[0].Permissions["contents"] != "write" || bodies[0].Permissions["issues"] != "read" {
		t.Errorf("token request = %+v, want the ceiling and no repository", bodies)
	}
	standaloneMint(t, a, conn)
	if len(bodies) != 1 {
		t.Errorf("a second mint made %d calls, want the cached token", len(bodies))
	}
}

// A connection with api_base_url mints at that URL. Only an Integration's
// connection may carry one.
func TestAPIBaseURL(t *testing.T) {
	var defaultCalls, overrideCalls []ghclient.InstallationTokenRequest
	defaultSrv, overrideSrv := tokenServer(t, "ghs_default", &defaultCalls), tokenServer(t, "ghs_override", &overrideCalls)
	logger := logging.NewLoggerWithOutput(io.Discard)
	var built []string
	a := New(ghclient.NewClient(defaultSrv.URL, logger), stubSecrets{pem: testKeyPEM(t)}, logger).
		WithAPIForBaseURL(func(baseURL, namespace string, _ map[string]string) API {
			built = append(built, namespace)
			return ghclient.NewClient(baseURL, logger)
		})
	conn := credentials.Connection{
		ID: "example|ghe", TenantID: "example", Name: "ghe", Adapter: credentials.AdapterGitHubApp, SecretRef: "ref",
		Integration: "ghe", Namespace: "kora-tenant-example",
		Config: mustConfig(t, config{AppID: "1", InstallationID: 42, APIBaseURL: overrideSrv.URL}),
	}
	if cred := standaloneMint(t, a, conn); cred.Token != "ghs_override" || len(overrideCalls) != 1 || len(defaultCalls) != 0 {
		t.Errorf("token %q, override calls %d, default calls %d", cred.Token, len(overrideCalls), len(defaultCalls))
	}
	// Each Connector gets a client for its own namespace, which decides the
	// private addresses it may connect to.
	conn.Namespace = "kora-tenant-other"
	open(t, a, conn)
	if len(built) != 2 || built[0] != "kora-tenant-example" || built[1] != "kora-tenant-other" {
		t.Errorf("clients built for %v, want one per connector with its namespace", built)
	}

	conn.Integration = ""
	if _, err := a.Open(conn); !errors.Is(err, credentials.ErrInvalidConfig) {
		t.Errorf("a standalone connection with api_base_url: err = %v, want ErrInvalidConfig", err)
	}
}

// A cached token is not reused after the connection's App, installation or
// API base URL changes. The connection's ID survives such an edit.
func TestTokenCacheFollowsTheConnectionConfig(t *testing.T) {
	var first, second []ghclient.InstallationTokenRequest
	firstSrv, secondSrv := tokenServer(t, "ghs_first", &first), tokenServer(t, "ghs_second", &second)
	logger := logging.NewLoggerWithOutput(io.Discard)
	a := New(ghclient.NewClient(firstSrv.URL, logger), stubSecrets{pem: testKeyPEM(t)}, logger).
		WithAPIForBaseURL(func(baseURL, _ string, _ map[string]string) API { return ghclient.NewClient(baseURL, logger) })
	a.now = func() time.Time { return time.Date(2026, 6, 6, 12, 0, 0, 0, time.UTC) }
	ceiling := map[string]string{"contents": "write"}
	conn := func(cfg config) credentials.Connection {
		cfg.Permissions = ceiling
		return credentials.Connection{
			ID: "example|github", TenantID: "example", Name: "github", Adapter: credentials.AdapterGitHubApp, SecretRef: "ref",
			Integration: "github", Namespace: "kora-tenant-example", Config: mustConfig(t, cfg),
		}
	}
	id := credentials.CallerIdentity{Action: "contents:write", Qualifier: "kora"}
	mint := func(cfg config) string {
		t.Helper()
		cred, err := open(t, a, conn(cfg)).Mint(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		return cred.Token
	}

	base := config{AppID: "1", InstallationID: 42}
	mint(base)
	mint(base)
	if len(first) != 1 {
		t.Fatalf("an unchanged connection minted %d times, want the cached token", len(first))
	}
	for name, edited := range map[string]config{
		"app id":       {AppID: "2", InstallationID: 42},
		"installation": {AppID: "1", InstallationID: 43},
	} {
		before := len(first)
		mint(edited)
		if len(first) != before+1 {
			t.Errorf("after the %s changed the cached token was reused", name)
		}
	}
	// The token minted at the first API is never returned for the second.
	if got := mint(config{AppID: "1", InstallationID: 42, APIBaseURL: secondSrv.URL}); got != "ghs_second" || len(second) != 1 {
		t.Errorf("after api_base_url changed: token %q, calls at the new API %d", got, len(second))
	}
}

// A narrowed mint asks GitHub for the requested permissions alone, caches
// them apart from the whole-connection token, and refuses a permission above
// the declared ceiling without calling GitHub.
func TestMintStandaloneNarrowed(t *testing.T) {
	var bodies []ghclient.InstallationTokenRequest
	srv := tokenServer(t, "ghs_narrow", &bodies)
	logger := logging.NewLoggerWithOutput(io.Discard)
	a := New(ghclient.NewClient(srv.URL, logger), stubSecrets{pem: testKeyPEM(t)}, logger)
	a.now = func() time.Time { return time.Date(2026, 6, 6, 12, 0, 0, 0, time.UTC) }
	ceiling := map[string]string{"checks": "write", "issues": "write", "contents": "read"}
	conn := credentials.Connection{
		ID: "example|github", TenantID: "example", Name: "github", Adapter: credentials.AdapterGitHubApp, SecretRef: "ref",
		Config: mustConfig(t, config{AppID: "1", InstallationID: 42, Permissions: ceiling}),
	}
	minter := open(t, a, conn).(credentials.StandaloneMinter)
	ctx := context.Background()

	narrow := map[string]string{"checks": "write", "issues": "read"}
	if _, err := minter.MintStandalone(ctx, narrow); err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 1 || len(bodies[0].Permissions) != 2 || bodies[0].Permissions["checks"] != "write" || bodies[0].Permissions["issues"] != "read" {
		t.Fatalf("token request = %+v, want the requested permissions", bodies)
	}
	if _, err := minter.MintStandalone(ctx, narrow); err != nil || len(bodies) != 1 {
		t.Errorf("a repeated narrowed mint: err %v, calls %d, want the cached token", err, len(bodies))
	}
	if _, err := minter.MintStandalone(ctx, nil); err != nil || len(bodies) != 2 {
		t.Errorf("a whole-connection mint after a narrowed one: err %v, calls %d, want a new token", err, len(bodies))
	}

	for name, above := range map[string]map[string]string{
		"a higher level":         {"contents": "write"},
		"a permission not there": {"pull_requests": "read"},
	} {
		if _, err := minter.MintStandalone(ctx, above); !errors.Is(err, credentials.ErrPermissionAboveCeiling) {
			t.Errorf("%s: err = %v, want ErrPermissionAboveCeiling", name, err)
		}
	}
	if len(bodies) != 2 {
		t.Errorf("a refused mint called GitHub: %d calls", len(bodies))
	}
}

// With no declared ceiling, the requested permissions go to GitHub unchanged
// and GitHub refuses what the installation lacks.
func TestMintStandaloneNarrowedWithoutACeiling(t *testing.T) {
	var bodies []ghclient.InstallationTokenRequest
	srv := tokenServer(t, "ghs_narrow", &bodies)
	logger := logging.NewLoggerWithOutput(io.Discard)
	a := New(ghclient.NewClient(srv.URL, logger), stubSecrets{pem: testKeyPEM(t)}, logger)
	conn := credentials.Connection{
		ID: "example|github", TenantID: "example", Name: "github", Adapter: credentials.AdapterGitHubApp, SecretRef: "ref",
		Config: mustConfig(t, config{AppID: "1", InstallationID: 42}),
	}
	requested := map[string]string{"checks": "write"}
	if _, err := open(t, a, conn).(credentials.StandaloneMinter).MintStandalone(context.Background(), requested); err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 1 || len(bodies[0].Permissions) != 1 || bodies[0].Permissions["checks"] != "write" {
		t.Errorf("token request = %+v, want the requested permissions", bodies)
	}
}
