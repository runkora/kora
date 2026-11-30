package operator

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

func TestValidateMCPServerAuthConnection(t *testing.T) {
	header := authHeader("x-api-key", "", "exa", "key")
	cases := []struct {
		name    string
		auth    MCPServerAuth
		forward bool
		wantErr error
	}{
		{"connection", MCPServerAuth{Connection: "github-example-org"}, false, nil},
		{"connection and headers", MCPServerAuth{Connection: "github-example-org", Headers: []MCPServerAuthHeader{header}}, false, ErrMCPServerAuthBothSources},
		{"not a name", MCPServerAuth{Connection: "GitHub/../x"}, false, ErrMCPServerBadAuthConnection},
		{"with forward", MCPServerAuth{Connection: "github-example-org"}, true, ErrMCPServerAuthWithForward},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spec := MCPServerSpec{Endpoint: "https://mcp.example.org/mcp", Auth: &tc.auth}
			if tc.forward {
				spec.CallerIdentity = CallerIdentityForward
			}
			if err := validateMCPServerSpec(spec, "github-example-org", systemNamespace); !errors.Is(err, tc.wantErr) {
				t.Errorf("validateMCPServerSpec = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

// ownedBy returns a controller reference to an Integration.
func ownedBy(name string, uid types.UID) []metav1.OwnerReference {
	yes := true
	return []metav1.OwnerReference{{APIVersion: GroupVersion.String(), Kind: "Integration", Name: name, UID: uid, Controller: &yes}}
}

func connectionServer(name string, owners []metav1.OwnerReference, connection string) *MCPServer {
	srv := mcpSrv(name, integrationNS, MCPServerSpec{Endpoint: "https://mcp.example.org/mcp", Auth: &MCPServerAuth{Connection: connection}})
	srv.OwnerReferences = owners
	return &srv
}

func ownedConnection(name string, owners []metav1.OwnerReference) *Connection {
	return &Connection{
		ObjectMeta: metav1.ObjectMeta{Namespace: integrationNS, Name: name, OwnerReferences: owners},
		Spec: ConnectionSpec{
			Adapter: "github_app", BaseHost: "github.com", SecretRef: name, SecretKey: "private-key.pem",
			Config: runtime.RawExtension{Raw: []byte(`{"app_id":"1","installation_id":2}`)},
		},
	}
}

// The token minted from a connection goes only to the MCPServer its
// Integration projects. Every other server that names it is refused.
func TestCheckAuthConnectionOwner(t *testing.T) {
	const integ, uid = "github-example-org", types.UID("uid-1")
	cases := []struct {
		name string
		srv  *MCPServer
		conn *Connection
		ok   bool
	}{
		{"projected pair", connectionServer(integ, ownedBy(integ, uid), integ), ownedConnection(integ, ownedBy(integ, uid)), true},
		{"hand-written server", connectionServer("mine", nil, integ), ownedConnection(integ, ownedBy(integ, uid)), false},
		// A copied controller reference: only the child with the Integration's name is the projected one.
		{"copied owner reference", connectionServer("mine", ownedBy(integ, uid), integ), ownedConnection(integ, ownedBy(integ, uid)), false},
		{"standalone connection", connectionServer(integ, ownedBy(integ, uid), integ), ownedConnection(integ, nil), false},
		{"connection of another integration", connectionServer(integ, ownedBy(integ, uid), integ), ownedConnection(integ, ownedBy(integ, "uid-2")), false},
		{"another connection", connectionServer(integ, ownedBy(integ, uid), "other"), ownedConnection("other", ownedBy(integ, uid)), false},
		{"no connection", connectionServer(integ, ownedBy(integ, uid), integ), nil, false},
		{"owner of another kind", connectionServer(integ, []metav1.OwnerReference{{APIVersion: "v1", Kind: "ConfigMap", Name: integ, UID: uid, Controller: ownedBy(integ, uid)[0].Controller}}, integ),
			ownedConnection(integ, ownedBy(integ, uid)), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := fake.NewClientBuilder().WithScheme(NewScheme())
			if tc.conn != nil {
				b = b.WithObjects(tc.conn)
			}
			err := checkAuthConnectionOwner(context.Background(), b.Build(), tc.srv)
			if tc.ok && err != nil || !tc.ok && !errors.Is(err, ErrMCPServerConnectionNotOwned) {
				t.Errorf("checkAuthConnectionOwner = %v, accepted want %v", err, tc.ok)
			}
		})
	}
}

// The registries carry the mint reference for the projected pair and nothing
// for a hand-written server, which is also marked Invalid.
func TestAuthConnectionAggregation(t *testing.T) {
	const integ, uid = "github-example-org", types.UID("uid-1")
	ctx := context.Background()
	tenant := tenantAt("example", "", t0)
	projected := connectionServer(integ, ownedBy(integ, uid), integ)
	handWritten := connectionServer("mine", nil, integ)
	// On another host, so the two connections do not conflict.
	standalone := ownedConnection("standalone", nil)
	standalone.Spec.Adapter, standalone.Spec.BaseHost = "apikey", "api.example.org"
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: integrationNS, Name: integ}, Data: map[string][]byte{"private-key.pem": []byte("pem")}}
	c := fake.NewClientBuilder().WithScheme(NewScheme()).
		WithObjects(&tenant, projected, handWritten, ownedConnection(integ, ownedBy(integ, uid)), standalone, secret,
			&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: integrationNS, Name: "standalone"}, Data: map[string][]byte{"private-key.pem": []byte("pem")}}).
		WithStatusSubresource(&MCPServer{}).Build()
	logger := logging.NewLoggerWithOutput(io.Discard)

	agg := NewMCPServerAggregator(c, logger)
	r := &MCPServerReconciler{Client: c, Scheme: c.Scheme(), PodReader: c, Aggregator: agg, Logger: logger}
	res, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(handWritten)})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, client.ObjectKeyFromObject(handWritten), handWritten); err != nil {
		t.Fatal(err)
	}
	cond := handWritten.Status.Conditions
	if handWritten.Status.Phase != MCPServerPhaseInvalid || len(cond) != 1 || cond[0].Reason != "SpecInvalid" ||
		cond[0].Message != ErrMCPServerConnectionNotOwned.Error() || res.RequeueAfter != declaredRetry {
		t.Errorf("hand-written server: phase %q conditions %+v requeue %v", handWritten.Status.Phase, cond, res.RequeueAfter)
	}

	cm := &corev1.ConfigMap{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: systemNamespace, Name: aggregatedMCPServersConfigMapName}, cm); err != nil {
		t.Fatal(err)
	}
	var servers []mcpServerRegistryEntry
	if err := json.Unmarshal([]byte(cm.Data[aggregatedMCPServersConfigMapKey]), &servers); err != nil {
		t.Fatal(err)
	}
	if len(servers) != 1 || servers[0].Name != integ || servers[0].TenantID != "example" ||
		servers[0].AuthConnection != integ || servers[0].IntegrationNamespace != integrationNS {
		t.Errorf("servers.json = %s", cm.Data[aggregatedMCPServersConfigMapKey])
	}

	if err := NewConnectionAggregator(c, logger).Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Get(ctx, client.ObjectKey{Namespace: systemNamespace, Name: aggregatedConnectionsConfigMapName}, cm); err != nil {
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
	if len(conns) != 2 || got[integ] != integ+"@"+integrationNS || got["standalone"] != "@"+integrationNS {
		t.Errorf("connections.json = %s", cm.Data[aggregatedConnectionsConfigMapKey])
	}
}
