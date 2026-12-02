package operator

import (
	"context"
	"io"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

const slackMCPEndpoint = "http://kora-slack-mcp.kora-system.svc.cluster.local:8100/mcp"

// slackMCPReplicas is the configured replica count, above 1 so a test tells it from a fixed 1.
const slackMCPReplicas = 3

// withSlackMCP configures kora's Slack MCP server for one test.
func withSlackMCP(t *testing.T) {
	t.Helper()
	Apply(Settings{PlatformMCPServers: []PlatformMCPServer{{Provider: "slack", Endpoint: slackMCPEndpoint, Deployment: "kora-slack-mcp", Replicas: slackMCPReplicas}}})
	t.Cleanup(func() { Apply(Settings{}) })
}

// A Slack Integration with a bot token projects an MCPServer at kora's Slack
// MCP server that sends the bot token. Without a bot token, or with its own
// API endpoint, it projects none.
func TestIntegrationProjectsSlackPlatformServer(t *testing.T) {
	withSlackMCP(t)
	integ := slackIntegration()
	f := newIntegrationFixture(t, integ, slackSecret())
	ctx, key := context.Background(), client.ObjectKeyFromObject(integ)
	f.reconcile(t, integ)

	srv := &MCPServer{}
	if err := f.c.Get(ctx, key, srv); err != nil {
		t.Fatal(err)
	}
	want := MCPServerAuthHeader{Name: "Authorization", Prefix: "Bearer ", SecretRef: MCPServerSecretRef{Name: "slack-engineering", Key: "bot-token"}}
	if srv.Spec.Endpoint != slackMCPEndpoint || srv.Spec.Auth == nil || len(srv.Spec.Auth.Headers) != 1 || srv.Spec.Auth.Headers[0] != want {
		t.Errorf("MCPServer spec = %+v", srv.Spec)
	}

	for name, change := range map[string]func(*Integration){
		"no bot token": func(i *Integration) {
			i.Spec.Slack.BotTokenRef = nil
			i.Spec.AccountLinking.EmailMatching = false
		},
		"its own API": func(i *Integration) { i.Spec.Endpoints.API = "https://slack.example.org/api" },
	} {
		t.Run(name, func(t *testing.T) {
			integ := slackIntegration()
			change(integ)
			f := newIntegrationFixture(t, integ, slackSecret())
			f.reconcile(t, integ)
			if err := f.c.Get(ctx, key, &MCPServer{}); !isNotFound(err) || err == nil {
				t.Errorf("MCPServer get = %v, want not found", err)
			}
		})
	}
}

// The Slack MCP server runs its configured replicas while an Integration projects a server
// at it, and none once the last such server is gone.
func TestMCPServerAggregatorScalesThePlatformServer(t *testing.T) {
	withSlackMCP(t)
	integ := slackIntegration()
	deploy := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Namespace: systemNamespace, Name: "kora-slack-mcp"}, Spec: appsv1.DeploymentSpec{Replicas: new(int32(1))}}
	f := newIntegrationFixture(t, integ, slackSecret(), deploy)
	ctx := context.Background()
	agg := NewMCPServerAggregator(f.c, logging.NewLoggerWithOutput(io.Discard))
	replicas := func() int32 {
		t.Helper()
		got := &appsv1.Deployment{}
		if err := f.c.Get(ctx, client.ObjectKeyFromObject(deploy), got); err != nil {
			t.Fatal(err)
		}
		return *got.Spec.Replicas
	}

	// A hand-declared server at the endpoint does not keep the server running.
	hand := &MCPServer{ObjectMeta: metav1.ObjectMeta{Namespace: integrationNS, Name: "slack-by-hand"}, Spec: MCPServerSpec{Endpoint: slackMCPEndpoint}}
	if err := f.c.Create(ctx, hand); err != nil {
		t.Fatal(err)
	}
	if err := agg.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if got := replicas(); got != 0 {
		t.Errorf("replicas with no Integration = %d, want 0", got)
	}

	f.reconcile(t, integ)
	if err := agg.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if got := replicas(); got != slackMCPReplicas {
		t.Errorf("replicas with a Slack Integration = %d, want %d", got, slackMCPReplicas)
	}

	if err := f.c.Delete(ctx, &MCPServer{ObjectMeta: metav1.ObjectMeta{Namespace: integrationNS, Name: integ.Name}}); err != nil {
		t.Fatal(err)
	}
	if err := agg.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if got := replicas(); got != 0 {
		t.Errorf("replicas after the projected server is gone = %d, want 0", got)
	}
}

// An install without the Slack MCP server has no Deployment to scale.
func TestMCPServerAggregatorSkipsAMissingPlatformServer(t *testing.T) {
	withSlackMCP(t)
	f := newIntegrationFixture(t)
	if err := NewMCPServerAggregator(f.c, logging.NewLoggerWithOutput(io.Discard)).Sync(context.Background()); err != nil {
		t.Errorf("Sync = %v, want no error", err)
	}
}
