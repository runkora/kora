package githubapp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/credentials"
	ghclient "github.com/runkora/kora/backend/internal/platform/clients/github"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// GitHub serves issues and pull requests under /issues and lists pull_requests
// as an alternative permission on the routes that accept either. Those routes
// carry pulls as an alternate, and only those.
func TestClassify_IssueRoutesCarryPullsAlternate(t *testing.T) {
	a := New(nil, stubSecrets{}, logging.NewLoggerWithOutput(io.Discard))
	conn := credentials.Connection{Config: mustConfig(t, config{AppID: "1", InstallationID: 1, Owner: "orbital"})}

	cases := []struct {
		name       string
		method     string
		path       string
		action     string
		alternates []string
	}{
		{"comment on the conversation", http.MethodPost, "/repos/orbital/kora/issues/1054/comments", "issues:write", []string{"pulls:write"}},
		{"label by number", http.MethodPost, "/repos/orbital/kora/issues/1054/labels", "issues:write", []string{"pulls:write"}},
		{"edit by number", http.MethodPatch, "/repos/orbital/kora/issues/1054", "issues:write", []string{"pulls:write"}},
		{"read one event by ID", http.MethodGet, "/repos/orbital/kora/issues/events/77", "issues:read", []string{"pulls:read"}},
		{"repository labels", http.MethodPost, "/repos/orbital/kora/labels", "issues:write", []string{"pulls:write"}},
		{"repository-wide comments", http.MethodGet, "/repos/orbital/kora/issues/comments", "issues:read", []string{"pulls:read"}},
		{"search issues without a repo term", http.MethodGet, "/search/issues?q=is:open", "issues:read", []string{"pulls:read"}},
		{"read one comment by ID", http.MethodGet, "/repos/orbital/kora/issues/comments/7", "issues:read", []string{"pulls:read"}},

		// GitHub lists issues alone.
		{"react on an issue body", http.MethodPost, "/repos/orbital/kora/issues/1054/reactions", "issues:write", nil},
		{"read one by number", http.MethodGet, "/repos/orbital/kora/issues/1054", "issues:read", nil},
		{"create an issue", http.MethodPost, "/repos/orbital/kora/issues", "issues:write", nil},
		{"list issues", http.MethodGet, "/repos/orbital/kora/issues", "issues:read", nil},
		{"pull request route", http.MethodPost, "/repos/orbital/kora/pulls/1054/reviews", "pulls:write", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(tc.method, "https://api.github.com"+tc.path, nil)
			if err != nil {
				t.Fatal(err)
			}
			got, err := open(t, a, conn).Classify(req)
			if err != nil {
				t.Fatalf("Classify: %v", err)
			}
			if got.Action != tc.action {
				t.Errorf("action = %q, want %q", got.Action, tc.action)
			}
			if !slices.Equal(got.Alternates, tc.alternates) {
				t.Errorf("alternates = %v, want %v", got.Alternates, tc.alternates)
			}
		})
	}
}

// mintedPermissions mints through the adapter against a stubbed GitHub API
// whose installation holds every category permission at write, and returns the
// permissions the installation token was requested with.
func mintedPermissions(t *testing.T, id credentials.CallerIdentity) map[string]string {
	t.Helper()
	every := map[string]string{"metadata": "read"}
	for _, perms := range categoryPermissions {
		for _, p := range perms {
			every[p] = "write"
		}
	}
	return mintedPermissionsOn(t, id, every)
}

// mintedPermissionsOn is mintedPermissions on an installation holding installed.
func mintedPermissionsOn(t *testing.T, id credentials.CallerIdentity, installed map[string]string) map[string]string {
	t.Helper()
	var body ghclient.InstallationTokenRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/app/installations/1" {
			_ = json.NewEncoder(w).Encode(map[string]any{"permissions": installed})
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{"token": "ghs_tok", "expires_at": "2026-07-22T13:00:00Z"})
	}))
	t.Cleanup(srv.Close)

	logger := logging.NewLoggerWithOutput(io.Discard)
	a := New(ghclient.NewClient(srv.URL, logger), stubSecrets{pem: testKeyPEM(t)}, logger)
	a.now = func() time.Time { return time.Date(2026, 7, 22, 12, 0, 0, 0, time.UTC) }
	conn := credentials.Connection{
		ID: "conn-1", TenantID: "example", Name: "github", Adapter: credentials.AdapterGitHubApp,
		SecretRef: "ref",
		Config:    mustConfig(t, config{AppID: "1", InstallationID: 1, Owner: "orbital"}),
	}
	if _, err := open(t, a, conn).Mint(context.Background(), id); err != nil {
		t.Fatalf("Mint: %v", err)
	}
	return body.Permissions
}

// A token for an issue-number route carries pull_requests only when the grant
// authorized it. Without it the token is exactly as narrow as before.
func TestMint_AlsoAuthorizedWidensByExactlyThoseActions(t *testing.T) {
	t.Run("pulls authorized", func(t *testing.T) {
		perms := mintedPermissions(t, credentials.CallerIdentity{
			TenantID: "example", Action: "issues:write", Qualifier: "kora",
			AlsoAuthorized: []string{"pulls:write"},
		})
		if perms["issues"] != "write" || perms["pull_requests"] != "write" {
			t.Errorf("permissions = %v, want issues:write and pull_requests:write", perms)
		}
		if perms["contents"] == "write" {
			t.Errorf("pulls:write must not widen contents beyond read, got %v", perms)
		}
	})

	t.Run("pulls not authorized", func(t *testing.T) {
		perms := mintedPermissions(t, credentials.CallerIdentity{
			TenantID: "example", Action: "issues:write", Qualifier: "kora",
		})
		if perms["issues"] != "write" {
			t.Errorf("permissions = %v, want issues:write", perms)
		}
		if _, ok := perms["pull_requests"]; ok {
			t.Errorf("token carries pull_requests without it being authorized: %v", perms)
		}
	})

	t.Run("a read alternate does not lower a write", func(t *testing.T) {
		perms := mintedPermissions(t, credentials.CallerIdentity{
			TenantID: "example", Action: "pulls:write", Qualifier: "kora",
			AlsoAuthorized: []string{"pulls:read"},
		})
		if perms["pull_requests"] != "write" {
			t.Errorf("pull_requests = %q, want write", perms["pull_requests"])
		}
	})
}
