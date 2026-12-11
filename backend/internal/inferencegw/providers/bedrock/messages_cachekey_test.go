package bedrock

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/middleware"
	"github.com/runkora/kora/backend/internal/platform/token"
)

const (
	agentSubject = "spiffe://runkora.test/tenant/t1/agent/coder"
	// wantKey is hex(HMAC-SHA256("bridge-test-secret", "t1/" + agentSubject + "/run-42")).
	wantKey = "19bed2330c0f3150c6bdb3e017e9427913e09722334661df5b67b140cc39b6d8"
)

func claimsFor(principal token.PrincipalType, tenant, subject string) *token.PlatformClaims {
	return &token.PlatformClaims{
		Subject: subject,
		Kora:    token.KoraClaims{TenantID: tenant, PrincipalType: principal},
	}
}

func claimsContext(t *testing.T, claims *token.PlatformClaims, path string) context.Context {
	t.Helper()
	var got context.Context
	handler := middleware.StripRunPrefix(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.Context() }))
	req := httptest.NewRequest(http.MethodPost, path, nil)
	req = req.WithContext(token.WithClaims(req.Context(), claims))
	handler.ServeHTTP(httptest.NewRecorder(), req)
	if got == nil {
		t.Fatalf("handler did not run for %s", path)
	}
	return got
}

func agentContext(t *testing.T, path string) context.Context {
	t.Helper()
	return claimsContext(t, claimsFor(token.PrincipalTypeAgent, "t1", agentSubject), path)
}

func humanContext(t *testing.T, path string) context.Context {
	t.Helper()
	return claimsContext(t, claimsFor(token.PrincipalTypeHuman, "t1", "user-1"), path)
}

func TestPromptCacheKey(t *testing.T) {
	t.Parallel()
	secret := []byte(testSecret)
	ctx := agentContext(t, "/run/run-42/v1/messages")

	got := promptCacheKey(ctx, secret)
	if got != wantKey {
		t.Errorf("key = %s, want %s", got, wantKey)
	}
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(got) {
		t.Errorf("key %q is not 64 hex characters", got)
	}

	different := map[string]string{
		"another run":       promptCacheKey(agentContext(t, "/run/run-43/v1/messages"), secret),
		"another tenant":    promptCacheKey(claimsContext(t, claimsFor(token.PrincipalTypeAgent, "t2", agentSubject), "/run/run-42/v1/messages"), secret),
		"another principal": promptCacheKey(claimsContext(t, claimsFor(token.PrincipalTypeAgent, "t1", agentSubject+"2"), "/run/run-42/v1/messages"), secret),
		"another secret":    promptCacheKey(ctx, []byte("other")),
	}
	for name, key := range different {
		if key == "" || key == got {
			t.Errorf("%s: key = %q, want a different key", name, key)
		}
	}
}

func TestPromptCacheKey_NoKey(t *testing.T) {
	t.Parallel()
	secret := []byte(testSecret)
	tests := map[string]struct {
		ctx    context.Context
		secret []byte
	}{
		"no secret":              {agentContext(t, "/run/run-42/v1/messages"), nil},
		"agent without a run":    {agentContext(t, "/v1/messages"), secret},
		"human with a run":       {humanContext(t, "/run/run-42/v1/messages"), secret},
		"no claims":              {context.Background(), secret},
		"human without a run":    {humanContext(t, "/v1/messages"), secret},
		"agent with an empty id": {claimsContext(t, claimsFor(token.PrincipalTypeAgent, "t1", agentSubject), "/v1/messages"), secret},
	}
	for name, tc := range tests {
		if key := promptCacheKey(tc.ctx, tc.secret); key != "" {
			t.Errorf("%s: key = %q, want none", name, key)
		}
	}
}

func TestNewCacheKeySecret(t *testing.T) {
	t.Parallel()
	a, b := newCacheKeySecret(), newCacheKeySecret()
	if len(a) != cacheKeySecretBytes || string(a) == string(b) {
		t.Errorf("secrets %x and %x: want two different %d byte values", a, b, cacheKeySecretBytes)
	}
}

func TestConnectorCacheKey_FlagOff(t *testing.T) {
	t.Parallel()
	c := &Connector{cacheKeySecret: []byte(testSecret)}
	ctx := agentContext(t, "/run/run-42/v1/messages")
	if got := c.cacheKey(ctx, messagesModel{PromptCacheKey: false}); got != "" {
		t.Errorf("key with the flag off = %q", got)
	}
	if got := c.cacheKey(ctx, messagesModel{PromptCacheKey: true}); got != wantKey {
		t.Errorf("key with the flag on = %q", got)
	}
}
