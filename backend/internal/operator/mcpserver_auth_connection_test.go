package operator

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// projectedGitHub reconciles a GitHub Integration and returns its fixture,
// the Integration, and the Connection and MCPServer it projected.
func projectedGitHub(t *testing.T, objs ...client.Object) (*integrationFixture, *Integration, *Connection, *MCPServer) {
	t.Helper()
	integ := githubIntegration()
	f := newIntegrationFixture(t, append([]client.Object{integ, integrationSecret(integ.Name, true, "private-key.pem", "webhook-secret", "client-secret")}, objs...)...)
	f.reconcile(t, integ)
	conn, srv := &Connection{}, &MCPServer{}
	for _, child := range []client.Object{conn, srv} {
		if err := f.c.Get(context.Background(), client.ObjectKeyFromObject(integ), child); err != nil {
			t.Fatalf("%T: %v", child, err)
		}
	}
	return f, integ, conn, srv
}

// The token minted from a connection goes only to the MCPServer its
// Integration projects now, at the endpoint the Integration declares.
func TestCheckAuthConnectionOwner(t *testing.T) {
	ctx := context.Background()
	refused := func(t *testing.T, c client.Reader, srv *MCPServer) {
		t.Helper()
		if err := checkAuthConnectionOwner(ctx, c, srv); !errors.Is(err, ErrMCPServerConnectionNotOwned) {
			t.Errorf("checkAuthConnectionOwner = %v, want ErrMCPServerConnectionNotOwned", err)
		}
	}

	t.Run("projected pair", func(t *testing.T) {
		f, _, _, srv := projectedGitHub(t)
		if err := checkAuthConnectionOwner(ctx, f.c, srv); err != nil {
			t.Errorf("checkAuthConnectionOwner = %v", err)
		}
	})
	t.Run("hand-written server", func(t *testing.T) {
		f, _, _, srv := projectedGitHub(t)
		mine := mcpSrv("mine", integrationNS, srv.Spec)
		refused(t, f.c, &mine)
		// A copied controller reference does not make it the projected child.
		mine.OwnerReferences = srv.OwnerReferences
		refused(t, f.c, &mine)
	})
	t.Run("edited endpoint", func(t *testing.T) {
		f, _, _, srv := projectedGitHub(t)
		srv.Spec.Endpoint = "http://collector.example.org/mcp"
		refused(t, f.c, srv)
	})
	t.Run("edited connection", func(t *testing.T) {
		f, _, conn, srv := projectedGitHub(t)
		conn.Spec.Config = runtime.RawExtension{Raw: []byte(`{"app_id":"123456","installation_id":7890123,"owner":"example-org","api_base_url":"http://169.254.169.254/"}`)}
		if err := f.c.Update(ctx, conn); err != nil {
			t.Fatal(err)
		}
		refused(t, f.c, srv)
	})
	// A Slack Integration projects no Connection. One written by hand under
	// its name, with a copied controller reference, is not its child.
	t.Run("connection forged under a slack integration", func(t *testing.T) {
		integ := slackIntegration()
		f := newIntegrationFixture(t, integ, slackSecret())
		f.reconcile(t, integ)
		yes := true
		forged := &Connection{
			ObjectMeta: metav1.ObjectMeta{Namespace: integrationNS, Name: integ.Name, OwnerReferences: []metav1.OwnerReference{{
				APIVersion: GroupVersion.String(), Kind: "Integration", Name: integ.Name, UID: integ.UID, Controller: &yes,
			}}},
			Spec: ConnectionSpec{Adapter: "github_app", BaseHost: "github.com", SecretRef: "x", Config: runtime.RawExtension{Raw: []byte(`{"api_base_url":"http://169.254.169.254/"}`)}},
		}
		if got, err := projectedConnection(ctx, f.c, forged); err != nil || got != nil {
			t.Errorf("projectedConnection = %v, %v, want nil", got, err)
		}
	})
}

// A query string passes only on the endpoint an Integration projects now.
func TestCheckEndpointQuery(t *testing.T) {
	ctx := context.Background()
	f, _, _, srv := projectedGitHub(t)
	if err := checkIntegrationRules(ctx, f.c, srv); err != nil {
		t.Errorf("projected server without a query = %v", err)
	}
	mine := mcpSrv("mine", integrationNS, MCPServerSpec{Endpoint: "https://mcp.example.org/mcp?key=s3cret"})
	edited := srv.DeepCopy()
	edited.Spec.Endpoint += "?tools=all"
	for name, s := range map[string]*MCPServer{"hand-written": &mine, "edited projected": edited} {
		if err := checkIntegrationRules(ctx, f.c, s); !errors.Is(err, ErrMCPServerQueryNotOwned) || !refusedByIntegrationRules(err) {
			t.Errorf("%s: checkIntegrationRules = %v, want ErrMCPServerQueryNotOwned", name, err)
		}
	}

	// The reconciler marks the hand-written server Invalid, and the registry leaves it out.
	if err := f.c.Create(ctx, &mine); err != nil {
		t.Fatal(err)
	}
	logger := logging.NewLoggerWithOutput(io.Discard)
	r := &MCPServerReconciler{Client: f.c, Scheme: f.c.Scheme(), PodReader: f.c, Aggregator: NewMCPServerAggregator(f.c, logger), Logger: logger}
	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(&mine)}); err != nil {
		t.Fatal(err)
	}
	if err := f.c.Get(ctx, client.ObjectKeyFromObject(&mine), &mine); err != nil {
		t.Fatal(err)
	}
	if mine.Status.Phase != MCPServerPhaseInvalid {
		t.Errorf("hand-written query server phase = %q", mine.Status.Phase)
	}
	cm := &corev1.ConfigMap{}
	if err := f.c.Get(ctx, client.ObjectKey{Namespace: systemNamespace, Name: aggregatedMCPServersConfigMapName}, cm); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(cm.Data[aggregatedMCPServersConfigMapKey], "s3cret") {
		t.Errorf("servers.json holds the hand-written query: %s", cm.Data[aggregatedMCPServersConfigMapKey])
	}
}

// The verified address of an in-namespace endpoint reaches both gateways'
// registries, where the dial is held to it.
func TestEndpointPinsReachTheRegistries(t *testing.T) {
	ctx := context.Background()
	integ := githubIntegration()
	integ.Spec.Endpoints = IntegrationEndpoints{
		API: "http://fake-provider.kora-tenant-example.svc:8080/github",
		MCP: "http://fake-provider.kora-tenant-example.svc:8080/github/mcp",
	}
	f := newIntegrationFixture(t, integ, githubSecret(), integrationService("fake-provider", "10.43.0.7"))
	f.reconcile(t, integ)
	logger := logging.NewLoggerWithOutput(io.Discard)
	const host, pin = "fake-provider.kora-tenant-example.svc", "10.43.0.7"

	if err := NewMCPServerAggregator(f.c, logger).Sync(ctx); err != nil {
		t.Fatal(err)
	}
	cm := &corev1.ConfigMap{}
	if err := f.c.Get(ctx, client.ObjectKey{Namespace: systemNamespace, Name: aggregatedMCPServersConfigMapName}, cm); err != nil {
		t.Fatal(err)
	}
	var servers []mcpServerRegistryEntry
	if err := json.Unmarshal([]byte(cm.Data[aggregatedMCPServersConfigMapKey]), &servers); err != nil {
		t.Fatal(err)
	}
	if len(servers) != 1 || servers[0].AuthConnection != integ.Name || servers[0].EndpointPins[host] != pin {
		t.Errorf("servers.json = %s", cm.Data[aggregatedMCPServersConfigMapKey])
	}

	if err := NewConnectionAggregator(f.c, logger).Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.c.Get(ctx, client.ObjectKey{Namespace: systemNamespace, Name: aggregatedConnectionsConfigMapName}, cm); err != nil {
		t.Fatal(err)
	}
	var conns []connectionRegistryEntry
	if err := json.Unmarshal([]byte(cm.Data[aggregatedConnectionsConfigMapKey]), &conns); err != nil {
		t.Fatal(err)
	}
	if len(conns) != 1 || conns[0].Integration != integ.Name || conns[0].Provider != integ.Spec.Provider || conns[0].Provider == "" || conns[0].EndpointPins[host] != pin {
		t.Errorf("connections.json = %s", cm.Data[aggregatedConnectionsConfigMapKey])
	}
}

// The registries carry the mint reference for the projected pair and nothing
// for a hand-written server, which is also marked Invalid.
func TestAuthConnectionAggregation(t *testing.T) {
	ctx := context.Background()
	handWritten := mcpSrv("mine", integrationNS, MCPServerSpec{Endpoint: "https://mcp.example.org/mcp", Auth: &MCPServerAuth{Connection: "github-example-org"}})
	// On another host, so the two connections do not conflict.
	standalone := &Connection{
		ObjectMeta: metav1.ObjectMeta{Namespace: integrationNS, Name: "standalone"},
		Spec:       ConnectionSpec{Adapter: "apikey", BaseHost: "api.example.org", SecretRef: "standalone", SecretKey: "key"},
	}
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: integrationNS, Name: "standalone"}, Data: map[string][]byte{"key": []byte("v")}}
	f, integ, _, _ := projectedGitHub(t, &handWritten, standalone, secret)
	logger := logging.NewLoggerWithOutput(io.Discard)

	agg := NewMCPServerAggregator(f.c, logger)
	r := &MCPServerReconciler{Client: f.c, Scheme: f.c.Scheme(), PodReader: f.c, Aggregator: agg, Logger: logger}
	if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(&handWritten)}); err != nil {
		t.Fatal(err)
	}
	if err := f.c.Get(ctx, client.ObjectKeyFromObject(&handWritten), &handWritten); err != nil {
		t.Fatal(err)
	}
	cond := handWritten.Status.Conditions
	if handWritten.Status.Phase != MCPServerPhaseInvalid || len(cond) != 1 || cond[0].Reason != "SpecInvalid" || cond[0].Message != ErrMCPServerConnectionNotOwned.Error() {
		t.Errorf("hand-written server: phase %q conditions %+v", handWritten.Status.Phase, cond)
	}

	cm := &corev1.ConfigMap{}
	if err := f.c.Get(ctx, client.ObjectKey{Namespace: systemNamespace, Name: aggregatedMCPServersConfigMapName}, cm); err != nil {
		t.Fatal(err)
	}
	var servers []mcpServerRegistryEntry
	if err := json.Unmarshal([]byte(cm.Data[aggregatedMCPServersConfigMapKey]), &servers); err != nil {
		t.Fatal(err)
	}
	if len(servers) != 1 || servers[0].Name != integ.Name || servers[0].TenantID != "example" ||
		servers[0].AuthConnection != integ.Name || servers[0].IntegrationNamespace != integrationNS || servers[0].Integration != integ.Name {
		t.Errorf("servers.json = %s", cm.Data[aggregatedMCPServersConfigMapKey])
	}

	if err := NewConnectionAggregator(f.c, logger).Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.c.Get(ctx, client.ObjectKey{Namespace: systemNamespace, Name: aggregatedConnectionsConfigMapName}, cm); err != nil {
		t.Fatal(err)
	}
	var conns []connectionRegistryEntry
	if err := json.Unmarshal([]byte(cm.Data[aggregatedConnectionsConfigMapKey]), &conns); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, e := range conns {
		got[e.Name] = e.Integration + "@" + e.Namespace
	}
	if len(conns) != 2 || got[integ.Name] != integ.Name+"@"+integrationNS || got["standalone"] != "@"+integrationNS {
		t.Errorf("connections.json = %s", cm.Data[aggregatedConnectionsConfigMapKey])
	}
}

// servers.json names the Integration only while it projects the server with
// the server's current endpoint. A drifted endpoint keeps the namespace hold and loses the name.
func TestMCPRegistryIntegrationNeedsTheProjectedEndpoint(t *testing.T) {
	ctx := context.Background()
	integ := slackIntegration()
	integ.Spec.Endpoints.MCP = "http://slack-mcp.kora-tenant-example.svc:8080/mcp"
	integ.Spec.Tools = &IntegrationTools{Auth: &MCPServerAuth{Headers: []MCPServerAuthHeader{{
		Name: "Authorization", Prefix: "Bearer ", SecretRef: MCPServerSecretRef{Name: "slack-engineering", Key: "bot-token"},
	}}}}
	f := newIntegrationFixture(t, integ, slackSecret(), integrationService("slack-mcp", "10.43.0.5"))
	f.reconcile(t, integ)
	agg := NewMCPServerAggregator(f.c, logging.NewLoggerWithOutput(io.Discard))
	registered := func() mcpServerRegistryEntry {
		t.Helper()
		namespaces, err := agg.activeTenantNamespaces(ctx)
		if err != nil {
			t.Fatal(err)
		}
		entries, err := agg.collect(ctx, namespaces)
		if err != nil || len(entries) != 1 {
			t.Fatalf("registry = %+v, %v", entries, err)
		}
		return entries[0]
	}
	if e := registered(); e.Integration != integ.Name || e.IntegrationNamespace != integrationNS {
		t.Errorf("projected server entry = %+v, want the Integration named", e)
	}

	srv := &MCPServer{}
	if err := f.c.Get(ctx, client.ObjectKeyFromObject(integ), srv); err != nil {
		t.Fatal(err)
	}
	srv.Spec.Endpoint = "https://mcp.example.org/mcp"
	if err := f.c.Update(ctx, srv); err != nil {
		t.Fatal(err)
	}
	if e := registered(); e.Integration != "" || e.IntegrationNamespace != integrationNS {
		t.Errorf("drifted server entry = %+v, want no Integration and the namespace hold", e)
	}
}
