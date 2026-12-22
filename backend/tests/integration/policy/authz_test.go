//go:build integration

// Package policy_test runs end-to-end authorisation tests against a live cluster.
//
// These tests exec into a temporary agent pod and make real HTTP requests
// through the Envoy sidecar → ext_authz → OPA sidecar chain with real JWTs
// from the identity-proxy. They also test the policy.Evaluator fetching
// bundles from the running policy-service.
//
// Prerequisites:
//
//	make up   (cluster running with services)
//	make auth-device-k3d                      (fresh user token at /tmp/kora_credentials.json)
//
// Run:
//
//	make test-integration
package policy_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	jwt "github.com/golang-jwt/jwt/v5"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/policy"
	"github.com/runkora/kora/backend/internal/platform/token"
)

const (
	defaultPolicyServiceURL = "http://localhost:8083"
	defaultGatewayAPIURL    = "https://api.local.runkora.io:8443"
	defaultFrontendURL      = "https://local.runkora.io:8443"
	defaultTenantID         = "example"
	defaultTenantNamespace  = "kora-tenant-example"
)

func policyServiceURL(t *testing.T) string {
	t.Helper()
	if v := os.Getenv("POLICY_SERVICE_URL"); v != "" {
		return v
	}
	return defaultPolicyServiceURL
}

func agentClaims(principalID string) *token.PlatformClaims {
	return &token.PlatformClaims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: principalID},
		Kora: token.KoraClaims{
			PrincipalType: token.PrincipalTypeAgent,
			TenantID:      defaultTenantID,
		},
	}
}

// ═══════════════════════════════════════════════════════════════════════════
// Agent policy through the OPA sidecar and the in-process evaluator
// ═══════════════════════════════════════════════════════════════════════════

func TestLiveCluster_Agent(t *testing.T) {
	pod, principal := policyAgentPod(t)
	waitForBundleRefresh(t)
	const inference = "http://kora-inference-gateway.kora-system.svc.cluster.local/v1"
	t.Run("AllowWithGrant", func(t *testing.T) {
		if status := kubectlExecWget(t, pod, inference+"/models"); status != http.StatusOK {
			t.Errorf("list models with inference:list: got %d", status)
		}
	})
	t.Run("DenyWithoutGrant", func(t *testing.T) {
		if status := kubectlExecWget(t, pod, inference+"/budgets/principals"); status != http.StatusForbidden {
			t.Errorf("read budgets without platform:budgets:read: got %d", status)
		}
	})
	t.Run("PlatformBypass", func(t *testing.T) {
		const jwks = "http://kora-identity.kora-system.svc.cluster.local/api/v1/identity/.well-known/jwks.json"
		if status := kubectlExecWget(t, pod, jwks); status != http.StatusOK {
			t.Errorf("fetch public keys: got %d", status)
		}
	})
	t.Run("EvaluatorAgainstRealBundle", func(t *testing.T) {
		evaluator := policy.NewEvaluator(policyServiceURL(t)+"/api/v1/policy/bundles", 30*time.Second, logging.NewLogger())
		claims := agentClaims(principal)
		for _, tt := range []struct {
			input   policy.CheckInput
			allowed bool
		}{
			{policy.CheckInput{Claims: claims, ResourceType: "inference", Action: "list"}, true},
			{policy.CheckInput{Claims: claims, ResourceType: "platform", PathSegments: []string{"budgets"}, Action: "read"}, false},
		} {
			result, err := evaluator.Check(t.Context(), tt.input)
			if err != nil {
				t.Fatal(err)
			}
			if result.Allow != tt.allowed {
				t.Errorf("%s:%s allowed = %t, want %t (%s)", tt.input.ResourceType, tt.input.Action, result.Allow, tt.allowed, result.Reason)
			}
		}
	})
}

// ═══════════════════════════════════════════════════════════════════════════
// Helpers
// ═══════════════════════════════════════════════════════════════════════════

// Provision through the scheduler. Only a bound pod can exercise the full
// identity-proxy and OPA chain. The model name is required but no run is started.
func policyAgentPod(t *testing.T) (podName, principal string) {
	t.Helper()
	slug := fmt.Sprintf("policy-check-%d", time.Now().UnixNano())
	if !createFixture(t, gatewayClient(), gatewayAPIURL(t)+"/api/v1/agent-types", map[string]any{
		"name": slug, "slug": slug, "model_id": "policy/integration",
		"grant_scopes": []string{"inference:list"},
	}) {
		t.Fatalf("agent %s already exists", slug)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	for ctx.Err() == nil {
		out, err := exec.CommandContext(ctx, "kubectl", "-n", defaultTenantNamespace, "get", "pods",
			"-l", "spiffe.io/agent="+slug, "-o", "jsonpath={.items[0].metadata.name}").Output()
		if pod := strings.TrimSpace(string(out)); err == nil && pod != "" {
			if err := exec.CommandContext(ctx, "kubectl", "-n", defaultTenantNamespace, "wait",
				"--for=condition=Ready", "pod/"+pod, "--timeout=180s").Run(); err != nil {
				t.Fatalf("wait for agent pod %s: %v", pod, err)
			}
			return pod, "spiffe://runkora.test/tenant/" + defaultTenantNamespace + "/agent/" + slug
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("waiting for bound pod of %s: %v", slug, ctx.Err())
	return "", ""
}

func kubectlExecWget(t *testing.T, pod, url string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "kubectl", "exec", pod,
		"-n", defaultTenantNamespace,
		"-c", "session-manager",
		"--",
		"wget", "-O", "/dev/null", "-S", "-T", "10", url,
	)
	output, err := cmd.CombinedOutput()
	outStr := string(output)

	for _, line := range strings.Split(outStr, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "HTTP/") {
			parts := strings.Fields(line)
			if len(parts) >= 2 {
				var code int
				if _, scanErr := fmt.Sscanf(parts[1], "%d", &code); scanErr == nil {
					return code
				}
			}
		}
	}

	// Fallback: parse wget's exit-based status. wget exits 8 for server errors.
	// Only match "server returned error: HTTP/1.1 NNN" to avoid false positives
	// from NNN appearing in URLs or other output.
	if err != nil {
		for _, code := range []int{403, 503, 400, 500, 502} {
			if strings.Contains(outStr, fmt.Sprintf("server returned error: HTTP/1.1 %d", code)) ||
				strings.Contains(outStr, fmt.Sprintf("server returned error: HTTP/1.0 %d", code)) {
				return code
			}
		}
	}
	if err == nil {
		return 200
	}

	t.Logf("wget output: %s", outStr)
	return 0
}

// createFixture deletes only records created by this request. Grants can
// already exist on a developer's cluster.
func createFixture(t *testing.T, client *http.Client, url string, body map[string]any) bool {
	t.Helper()
	bearer := "Bearer " + loadUserToken(t)
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", bearer)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("create %s: %v", url, err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK, http.StatusConflict:
		return false
	case http.StatusCreated:
	default:
		t.Fatalf("create %s: %s", url, resp.Status)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil || created.ID == "" {
		t.Fatalf("create %s: missing ID: %v", url, err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		delReq, err := http.NewRequestWithContext(ctx, http.MethodDelete, url+"/"+created.ID, nil)
		if err != nil {
			t.Error(err)
			return
		}
		delReq.Header.Set("Authorization", bearer)
		deleted, err := client.Do(delReq)
		if err != nil {
			t.Errorf("cleanup %s: %v", url, err)
			return
		}
		defer deleted.Body.Close()
		if deleted.StatusCode != http.StatusNoContent && deleted.StatusCode != http.StatusNotFound {
			t.Errorf("cleanup %s/%s: %s", url, created.ID, deleted.Status)
		}
	})
	return true
}

func loadUserToken(t *testing.T) string {
	t.Helper()

	data, err := os.ReadFile("/tmp/kora_credentials.json")
	if err != nil {
		t.Fatal("no credentials file at /tmp/kora_credentials.json — run: make auth-device-k3d")
	}

	var creds struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(data, &creds); err != nil {
		t.Fatalf("parse credentials: %v", err)
	}
	if creds.AccessToken == "" {
		t.Fatal("empty access_token in credentials file")
	}
	return creds.AccessToken
}

// waitForBundleRefresh waits long enough for a per-tenant OPA sidecar bundle
// to refresh. The per-tenant OPA polls with min=30s / max=60s, so 65s covers
// a full cycle from the moment a grant is written.
func waitForBundleRefresh(t *testing.T) {
	t.Helper()
	t.Log("waiting 65s for OPA bundle refresh...")
	time.Sleep(65 * time.Second)
}

// waitForGatewayBundleRefresh waits long enough for the opa-gateway bundle to
// refresh. The gateway OPA polls every 15s to 30s by default
// (opaGateway.bundlePolling), so 65s covers a full cycle with headroom.
func waitForGatewayBundleRefresh(t *testing.T) {
	t.Helper()
	t.Log("waiting 65s for OPA gateway bundle refresh...")
	time.Sleep(65 * time.Second)
}

func gatewayAPIURL(t *testing.T) string {
	t.Helper()
	if v := os.Getenv("GATEWAY_API_URL"); v != "" {
		return v
	}
	return defaultGatewayAPIURL
}

func frontendURL(t *testing.T) string {
	t.Helper()
	if v := os.Getenv("FRONTEND_URL"); v != "" {
		return v
	}
	return defaultFrontendURL
}

// gatewayClient returns an HTTP client suitable for talking to the local dev
// gateway. TLS verification is skipped because the local cert is
// mkcert-issued and may not be trusted by the test runner's root store.
// Redirects are not followed so 3xx responses surface directly.
func gatewayClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // local dev cert
		},
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Timeout: 10 * time.Second,
	}
}

// jwtSub decodes a JWT without verifying the signature and returns its sub claim.
func jwtSub(t *testing.T, rawToken string) string {
	t.Helper()
	p := jwt.NewParser()
	claims := jwt.MapClaims{}
	_, _, err := p.ParseUnverified(rawToken, claims)
	if err != nil {
		t.Fatalf("parse token: %v", err)
	}
	sub, _ := claims["sub"].(string)
	if sub == "" {
		t.Fatal("token has no sub claim")
	}
	return sub
}

// ═══════════════════════════════════════════════════════════════════════════
// Layer 3: OPA gateway ext_authz (external ingress)
//
// These tests hit the cluster through the public ingress gateway at
// api.local.runkora.io:8443. The opa-gateway pod acts as the
// ext_authz filter — authz_gateway.rego is evaluated for every request.
//
// Prerequisites: same as Layer 1/2 plus the opa-gateway pod must be Ready
// (its readiness probe waits for the gateway bundle to activate).
// ═══════════════════════════════════════════════════════════════════════════

func TestLiveCluster_Layer3_Gateway_NoToken(t *testing.T) {
	req, err := http.NewRequest("GET", gatewayAPIURL(t)+"/v1/models", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	resp, err := gatewayClient().Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Errorf("expected 403 without token, got %d", resp.StatusCode)
	}
}

func TestLiveCluster_Layer3_Gateway_InvalidToken(t *testing.T) {
	req, err := http.NewRequest("GET", gatewayAPIURL(t)+"/v1/models", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer not.a.real.jwt")
	resp, err := gatewayClient().Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Errorf("expected 403 with invalid token, got %d", resp.StatusCode)
	}
}

func TestLiveCluster_Layer3_Gateway_HealthBypass(t *testing.T) {
	// /health is listed in authz_gateway.rego _is_platform_internal_path.
	req, err := http.NewRequest("GET", gatewayAPIURL(t)+"/health", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	resp, err := gatewayClient().Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("unexpected health response: %s", resp.Status)
	}
}

func TestLiveCluster_Layer3_Gateway_FrontendHostBypass(t *testing.T) {
	// Traffic whose :authority matches data.config.frontend_host bypasses JWT
	// enforcement — the frontend BFF uses iron-session cookies, not bearer tokens.
	req, err := http.NewRequest("GET", frontendURL(t), nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	resp, err := gatewayClient().Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && (resp.StatusCode < 301 || resp.StatusCode > 308 || resp.Header.Get("Location") == "") {
		t.Errorf("unexpected frontend response: %s", resp.Status)
	}
}

func TestLiveCluster_Layer3_Gateway_AllowWithGrant(t *testing.T) {
	userToken := loadUserToken(t)
	userSub := jwtSub(t, userToken)

	createFixture(t, http.DefaultClient, policyServiceURL(t)+"/api/v1/policy/grants", map[string]any{
		"principal_type": "HUMAN", "principal_id": userSub,
		"scopes": []string{"inference:invoke", "inference:list"},
	})
	waitForGatewayBundleRefresh(t)

	req, err := http.NewRequest("GET", gatewayAPIURL(t)+"/v1/models", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+userToken)
	resp, err := gatewayClient().Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("unexpected models response: %s", resp.Status)
	}
}
