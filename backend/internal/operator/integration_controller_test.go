package operator

import (
	"context"
	"encoding/json"
	"io"
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	dv1 "github.com/runkora/kora/backend/internal/platform/declarative/v1alpha1"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const integrationNS = "kora-tenant-example"

// integrationFixture holds a fake cluster with tenant example and one reconciler.
type integrationFixture struct {
	c client.Client
	r *IntegrationReconciler
}

func newIntegrationFixture(t *testing.T, objs ...client.Object) *integrationFixture {
	t.Helper()
	tenant := tenantAt("example", "", t0)
	c := fake.NewClientBuilder().WithScheme(NewScheme()).
		WithObjects(append([]client.Object{&tenant}, objs...)...).
		WithStatusSubresource(&Integration{}, &dv1.TriggerSource{}, &MCPServer{}).Build()
	logger := logging.NewLoggerWithOutput(io.Discard)
	return &integrationFixture{c: c, r: &IntegrationReconciler{
		Client: c, Scheme: c.Scheme(), Registry: NewIntegrationAggregator(c, logger), Logger: logger,
		AllowInNamespaceProviderEndpoints: true,
	}}
}

// reconcile runs one pass and reloads the Integration.
func (f *integrationFixture) reconcile(t *testing.T, integ *Integration) {
	t.Helper()
	if _, err := f.r.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(integ)}); err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if err := f.c.Get(context.Background(), client.ObjectKeyFromObject(integ), integ); err != nil {
		t.Fatal(err)
	}
}

// childrenReady marks the TriggerSource Ready and the MCPServer Aggregated, as their reconcilers do.
func (f *integrationFixture) childrenReady(t *testing.T, name string) {
	t.Helper()
	ctx, key := context.Background(), client.ObjectKey{Namespace: integrationNS, Name: name}
	ts := &dv1.TriggerSource{}
	if err := f.c.Get(ctx, key, ts); err != nil {
		t.Fatal(err)
	}
	ts.Status = dv1.TriggerSourceStatus{Status: readyStatus("src-1"), WebhookPath: "/api/v1/webhooks/src-1"}
	if err := f.c.Status().Update(ctx, ts); err != nil {
		t.Fatal(err)
	}
	srv := &MCPServer{}
	if err := f.c.Get(ctx, key, srv); err != nil {
		if isNotFound(err) {
			return
		}
		t.Fatal(err)
	}
	srv.Status.Phase = MCPServerPhaseAggregated
	if err := f.c.Status().Update(ctx, srv); err != nil {
		t.Fatal(err)
	}
}

func (f *integrationFixture) registry(t *testing.T) []integrationRegistryEntry {
	t.Helper()
	cm := &corev1.ConfigMap{}
	if err := f.c.Get(context.Background(), client.ObjectKey{Namespace: systemNamespace, Name: integrationsConfigMapName}, cm); err != nil {
		t.Fatal(err)
	}
	var entries []integrationRegistryEntry
	if err := json.Unmarshal([]byte(cm.Data[integrationsConfigMapKey]), &entries); err != nil {
		t.Fatal(err)
	}
	return entries
}

func integrationSecret(name string, labeled bool, keys ...string) *corev1.Secret {
	s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: integrationNS, Name: name}, Data: map[string][]byte{}}
	if labeled {
		s.Labels = map[string]string{TriggerSourceSecretLabel: "true"}
	}
	for _, k := range keys {
		s.Data[k] = []byte("value-of-" + k)
	}
	return s
}

func githubIntegration() *Integration {
	ref := func(key string) dv1.SecretKeyRef { return dv1.SecretKeyRef{Name: "github-example-org", Key: key} }
	integ := &Integration{
		ObjectMeta: meta0(integrationNS, "github-example-org", 0),
		Spec: IntegrationSpec{
			Provider: "github",
			GitHub: &IntegrationGitHub{
				AppID: "123456", InstallationID: 7890123, Owner: "example-org",
				PrivateKeyRef: ref("private-key.pem"), WebhookSecretRef: ref("webhook-secret"),
				Permissions: map[string]string{"contents": "write"},
			},
			AccountLinking: &IntegrationAccountLinking{ClientID: "Iv1.0123", ClientSecretRef: ref("client-secret")},
			Endpoints:      IntegrationEndpoints{API: "https://ghe.example.org/api/v3", MCP: "https://mcp.example.org/mcp/"},
		},
	}
	integ.Annotations = map[string]string{declarative.AnnotationRepository: "github.com/example-org/platform-config"}
	return integ
}

// githubWithServiceEndpoint points the sign-in token endpoint at a Service of the namespace.
func githubWithServiceEndpoint() *Integration {
	i := githubIntegration()
	i.Spec.Endpoints.OAuthToken = "http://fake-provider.kora-tenant-example.svc:8080/token"
	return i
}

func slackIntegration() *Integration {
	ref := func(key string) dv1.SecretKeyRef { return dv1.SecretKeyRef{Name: "slack-engineering", Key: key} }
	bot := ref("bot-token")
	return &Integration{
		ObjectMeta: meta0(integrationNS, "slack-engineering", 0),
		Spec: IntegrationSpec{
			Provider:    "slack",
			DisplayName: "Engineering",
			Slack:       &IntegrationSlack{TeamID: "T04E8R1LP", SigningSecretRef: ref("signing-secret"), BotTokenRef: &bot},
			AccountLinking: &IntegrationAccountLinking{
				ClientID: "4012345678.5012345678", ClientSecretRef: ref("client-secret"), EmailMatching: true,
			},
		},
	}
}

// integrationService is a ClusterIP Service with a selector, the only kind an endpoint may name.
func integrationService(name, clusterIP string) *corev1.Service {
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Namespace: integrationNS, Name: name},
		Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, ClusterIP: clusterIP, Selector: map[string]string{"app": name}},
	}
}

func githubSecret() *corev1.Secret {
	return integrationSecret("github-example-org", true, "private-key.pem", "webhook-secret", "client-secret")
}

func slackSecret() *corev1.Secret {
	return integrationSecret("slack-engineering", true, "signing-secret", "bot-token", "client-secret")
}

func integrationCondition(t *testing.T, integ *Integration, condType string) metav1.Condition {
	t.Helper()
	c := meta.FindStatusCondition(integ.Status.Conditions, condType)
	if c == nil {
		t.Fatalf("no %s condition", condType)
	}
	return *c
}

// A GitHub Integration projects three children it owns, reports them not
// ready until their reconcilers finish, and then reports Ready.
func TestIntegrationProjectsGitHubChildren(t *testing.T) {
	integ := githubIntegration()
	f := newIntegrationFixture(t, integ, githubSecret())
	ctx, key := context.Background(), client.ObjectKeyFromObject(integ)

	f.reconcile(t, integ)
	if c := integrationCondition(t, integ, condProjected); c.Reason != reasonChildNotReady {
		t.Errorf("Projected before the children are ready = %+v", c)
	}
	if integ.Status.Fault == nil || integ.Status.Fault.Kind != faultOutOfSync {
		t.Errorf("fault = %+v, want out_of_sync", integ.Status.Fault)
	}

	ts, conn, srv := &dv1.TriggerSource{}, &Connection{}, &MCPServer{}
	for _, child := range []client.Object{ts, conn, srv} {
		if err := f.c.Get(ctx, key, child); err != nil {
			t.Fatalf("%T: %v", child, err)
		}
		if !metav1.IsControlledBy(child, integ) {
			t.Errorf("%T has no controller reference to the Integration: %+v", child, child.GetOwnerReferences())
		}
		labels := child.GetLabels()
		if labels[IntegrationLabel] != integ.Name || labels[managedByLabel] != managedByValue {
			t.Errorf("%T labels = %v", child, labels)
		}
		if got := child.GetAnnotations()[declarative.AnnotationRepository]; got != "github.com/example-org/platform-config" {
			t.Errorf("%T repository annotation = %q", child, got)
		}
	}
	if ts.Spec.Provider != "github" || ts.Spec.SigningSecretRef != (dv1.SecretKeyRef{Name: "github-example-org", Key: "webhook-secret"}) || !ts.Spec.Enabled {
		t.Errorf("TriggerSource spec = %+v", ts.Spec)
	}
	var config map[string]any
	if err := json.Unmarshal(conn.Spec.Config.Raw, &config); err != nil {
		t.Fatal(err)
	}
	if conn.Spec.Adapter != "github_app" || conn.Spec.BaseHost != "github.com" || conn.Spec.SecretRef != "github-example-org" || conn.Spec.SecretKey != "private-key.pem" ||
		config["app_id"] != "123456" || config["installation_id"] != float64(7890123) || config["owner"] != "example-org" ||
		config["api_base_url"] != "https://ghe.example.org/api/v3" || config["permissions"].(map[string]any)["contents"] != "write" {
		t.Errorf("Connection spec = %+v config = %v", conn.Spec, config)
	}
	// The credential is minted from the projected Connection, which carries the Integration's name.
	if srv.Spec.Endpoint != "https://mcp.example.org/mcp/" || srv.Spec.DisplayName != "GitHub example-org" ||
		srv.Spec.Description != "GitHub repositories, issues, pull requests and Actions for example-org." ||
		srv.Spec.Auth == nil || srv.Spec.Auth.Connection != integ.Name || len(srv.Spec.Auth.Headers) != 0 {
		t.Errorf("MCPServer spec = %+v auth = %+v", srv.Spec, srv.Spec.Auth)
	}

	// With no declared endpoint at all the server is GitHub's hosted one.
	integ.Spec.Endpoints.MCP, integ.Spec.Endpoints.API = "", ""
	if err := f.c.Update(ctx, integ); err != nil {
		t.Fatal(err)
	}
	f.reconcile(t, integ)
	if err := f.c.Get(ctx, key, srv); err != nil || srv.Spec.Endpoint != "https://api.githubcopilot.com/mcp/x/all" {
		t.Errorf("default endpoint = %q, err %v", srv.Spec.Endpoint, err)
	}

	f.childrenReady(t, integ.Name)
	f.reconcile(t, integ)
	for _, typ := range []string{condAccepted, condProjected, condReady} {
		if c := integrationCondition(t, integ, typ); c.Status != metav1.ConditionTrue {
			t.Errorf("%s = %+v", typ, c)
		}
	}
	want := IntegrationChildren{TriggerSource: integ.Name, Connection: integ.Name, MCPServer: integ.Name}
	if integ.Status.Children != want || integ.Status.WebhookPath != "/api/v1/webhooks/src-1" || integ.Status.Fault != nil {
		t.Errorf("status = %+v", integ.Status)
	}
}

// Removing the bot token removes the Slack Integration's Connection.
func TestIntegrationRemovesSlackConnectionWithTheBotToken(t *testing.T) {
	integ := slackIntegration()
	f := newIntegrationFixture(t, integ, slackSecret())
	ctx, key := context.Background(), client.ObjectKeyFromObject(integ)

	f.reconcile(t, integ)
	if err := f.c.Get(ctx, key, &Connection{}); err != nil {
		t.Fatalf("Connection get with a bot token = %v", err)
	}
	integ.Spec.Slack.BotTokenRef, integ.Spec.AccountLinking = nil, nil
	if err := f.c.Update(ctx, integ); err != nil {
		t.Fatal(err)
	}
	f.reconcile(t, integ)
	f.childrenReady(t, integ.Name)
	f.reconcile(t, integ)
	if want := (IntegrationChildren{TriggerSource: integ.Name}); integ.Status.Children != want {
		t.Errorf("children = %+v, want the TriggerSource only", integ.Status.Children)
	}
	if err := f.c.Get(ctx, key, &Connection{}); !isNotFound(err) || err == nil {
		t.Errorf("Connection get after the bot token is removed = %v, want not found", err)
	}
}

// A Slack Integration projects a TriggerSource and a Connection for the bot
// token, and an MCPServer with the declared headers once the resource names an endpoint.
func TestIntegrationProjectsSlackChildren(t *testing.T) {
	integ := slackIntegration()
	f := newIntegrationFixture(t, integ, slackSecret(), integrationService("slack-mcp", "10.43.0.5"))
	ctx, key := context.Background(), client.ObjectKeyFromObject(integ)

	f.reconcile(t, integ)
	f.childrenReady(t, integ.Name)
	f.reconcile(t, integ)
	if want := (IntegrationChildren{TriggerSource: integ.Name, Connection: integ.Name}); integ.Status.Children != want {
		t.Errorf("children = %+v, want the TriggerSource and the Connection", integ.Status.Children)
	}
	if c := integrationCondition(t, integ, condReady); c.Status != metav1.ConditionTrue {
		t.Errorf("Ready = %+v", c)
	}
	conn := &Connection{}
	if err := f.c.Get(ctx, key, conn); err != nil {
		t.Fatal(err)
	}
	if s := conn.Spec; s.Adapter != "slack_bot" || s.BaseHost != "" || s.SecretRef != "slack-engineering" || s.SecretKey != "bot-token" {
		t.Errorf("Connection spec = %+v, want the bot token and no host", s)
	}
	// The registry names the Integration for a Connection with no config, which the mint endpoint requires.
	conn.Spec.Config.Raw = nil
	if owner, err := projectedConnection(ctx, f.c, conn); err != nil || owner == nil || owner.Name != integ.Name {
		t.Errorf("projectedConnection = %v, %v, want the Integration", owner, err)
	}

	integ.Spec.Endpoints.MCP = "http://slack-mcp.kora-tenant-example.svc:8080/mcp"
	integ.Spec.Tools = &IntegrationTools{Auth: &MCPServerAuth{Headers: []MCPServerAuthHeader{{
		Name: "Authorization", Prefix: "Bearer ", SecretRef: MCPServerSecretRef{Name: "slack-engineering", Key: "bot-token"},
	}}}}
	if err := f.c.Update(ctx, integ); err != nil {
		t.Fatal(err)
	}
	f.reconcile(t, integ)
	srv := &MCPServer{}
	if err := f.c.Get(ctx, key, srv); err != nil {
		t.Fatal(err)
	}
	if srv.Spec.DisplayName != "Slack Engineering" || srv.Spec.Description != "Slack channels, threads and messages in the Engineering workspace." ||
		srv.Spec.Auth == nil || srv.Spec.Auth.Headers[0].SecretRef.Key != "bot-token" {
		t.Errorf("MCPServer spec = %+v", srv.Spec)
	}

	off := false
	integ.Spec.Tools.Enabled = &off
	if err := f.c.Update(ctx, integ); err != nil {
		t.Fatal(err)
	}
	f.reconcile(t, integ)
	if err := f.c.Get(ctx, key, &MCPServer{}); !isNotFound(err) || err == nil {
		t.Errorf("MCPServer get after tools.enabled false = %v, want not found", err)
	}
	if integ.Status.Children.MCPServer != "" {
		t.Errorf("children = %+v", integ.Status.Children)
	}
}

func planeIntegration() *Integration {
	ref := func(key string) dv1.SecretKeyRef { return dv1.SecretKeyRef{Name: "plane-kora", Key: key} }
	return &Integration{
		ObjectMeta: meta0(integrationNS, "plane-kora", 0),
		Spec: IntegrationSpec{
			Provider: "plane",
			Plane:    &IntegrationPlane{WorkspaceSlug: "kora", APITokenRef: ref("api-token"), WebhookSecretRef: ref("webhook-secret")},
		},
	}
}

// A Plane integration projects a plane source, an apikey connection that sends
// X-API-Key, and an MCPServer with the token as the bearer and the workspace
// slug as a static header.
func TestIntegrationProjectsPlaneChildren(t *testing.T) {
	integ := planeIntegration()
	f := newIntegrationFixture(t, integ, integrationSecret("plane-kora", true, "api-token", "webhook-secret"))
	ctx, key := context.Background(), client.ObjectKeyFromObject(integ)

	f.reconcile(t, integ)
	f.childrenReady(t, integ.Name)
	f.reconcile(t, integ)
	if want := (IntegrationChildren{TriggerSource: integ.Name, Connection: integ.Name, MCPServer: integ.Name}); integ.Status.Children != want {
		t.Errorf("children = %+v", integ.Status.Children)
	}
	if c := integrationCondition(t, integ, condReady); c.Status != metav1.ConditionTrue {
		t.Errorf("Ready = %+v", c)
	}
	ts, conn, srv := &dv1.TriggerSource{}, &Connection{}, &MCPServer{}
	for _, obj := range []client.Object{ts, conn, srv} {
		if err := f.c.Get(ctx, key, obj); err != nil {
			t.Fatal(err)
		}
	}
	if ts.Spec.Provider != "plane" || ts.Spec.SigningSecretRef != (dv1.SecretKeyRef{Name: "plane-kora", Key: "webhook-secret"}) ||
		ts.Spec.Config == nil || string(ts.Spec.Config.Raw) != `{"workspace_url":"https://app.plane.so/kora"}` {
		t.Errorf("TriggerSource spec = %+v", ts.Spec)
	}
	if conn.Spec.Adapter != "apikey" || conn.Spec.BaseHost != "api.plane.so" || conn.Spec.SecretKey != "api-token" ||
		string(conn.Spec.Config.Raw) != `{"headers":[{"name":"X-API-Key"}]}` {
		t.Errorf("Connection spec = %+v %s", conn.Spec, conn.Spec.Config.Raw)
	}
	wantAuth := &MCPServerAuth{Headers: []MCPServerAuthHeader{{Name: "Authorization", Prefix: "Bearer ", SecretRef: MCPServerSecretRef{Name: "plane-kora", Key: "api-token"}}}}
	if srv.Spec.Endpoint != "https://mcp.plane.so/http/api-key/mcp" || srv.Spec.DisplayName != "Plane kora" ||
		!reflect.DeepEqual(srv.Spec.Auth, wantAuth) || !reflect.DeepEqual(srv.Spec.Headers, []MCPServerHeader{{Name: "x-workspace-slug", Value: "kora"}}) {
		t.Errorf("MCPServer spec = %+v", srv.Spec)
	}
	if err := validateMCPServerSpec(srv.Spec, srv.Name, srv.Namespace); err != nil {
		t.Errorf("the projected MCPServer is invalid: %v", err)
	}

	// Self-hosted: the default endpoint moves to the instance's /mcp path.
	integ.Spec.Endpoints.API = "https://plane.example.org"
	if err := f.c.Update(ctx, integ); err != nil {
		t.Fatal(err)
	}
	f.reconcile(t, integ)
	if err := f.c.Get(ctx, key, srv); err != nil {
		t.Fatal(err)
	}
	if err := f.c.Get(ctx, key, conn); err != nil {
		t.Fatal(err)
	}
	if srv.Spec.Endpoint != "https://plane.example.org/mcp/http/api-key/mcp" || conn.Spec.BaseHost != "plane.example.org" {
		t.Errorf("self-hosted endpoint %q, base host %q", srv.Spec.Endpoint, conn.Spec.BaseHost)
	}

	// A declared credential that names the workspace header keeps it.
	integ.Spec.Tools = &IntegrationTools{Auth: &MCPServerAuth{Headers: []MCPServerAuthHeader{
		{Name: "Authorization", Prefix: "Bearer ", SecretRef: MCPServerSecretRef{Name: "plane-kora", Key: "api-token"}},
		{Name: "X-Workspace-Slug", SecretRef: MCPServerSecretRef{Name: "plane-kora", Key: "api-token"}},
	}}}
	if err := f.c.Update(ctx, integ); err != nil {
		t.Fatal(err)
	}
	f.reconcile(t, integ)
	if err := f.c.Get(ctx, key, srv); err != nil {
		t.Fatal(err)
	}
	if len(srv.Spec.Headers) != 0 || len(srv.Spec.Auth.Headers) != 2 {
		t.Errorf("MCPServer spec with a declared workspace header = %+v", srv.Spec)
	}

	// The workspace token is identity's bot token, copied only with account linking on.
	for _, linking := range []bool{false, true} {
		integ.Spec.AccountLinking = nil
		if linking {
			integ.Spec.AccountLinking = &IntegrationAccountLinking{ClientID: "c", ClientSecretRef: dv1.SecretKeyRef{Name: "plane-kora", Key: "api-token"}}
		}
		secrets := map[string][]byte{}
		if err := f.r.Registry.collectSecrets(ctx, integ, secrets); err != nil {
			t.Fatal(err)
		}
		if _, ok := secrets[integrationNS+".plane-kora.bot-token"]; ok != linking {
			t.Errorf("account linking %v: copied secrets = %v", linking, secrets)
		}
	}
}

// A GitLab integration projects a gitlab source with its group and mode, an
// apikey connection that sends git requests as HTTP Basic, and GitLab's MCP
// server with the token as the bearer and the toolsets as a static header.
func TestIntegrationProjectsGitLabChildren(t *testing.T) {
	ref := func(key string) dv1.SecretKeyRef { return dv1.SecretKeyRef{Name: "gitlab-example", Key: key} }
	integ := &Integration{
		ObjectMeta: meta0(integrationNS, "gitlab-example", 0),
		Spec: IntegrationSpec{
			Provider: "gitlab",
			GitLab:   &IntegrationGitLab{Group: "example-org", TokenRef: ref("token"), WebhookSecretRef: ref("webhook-secret")},
		},
	}
	f := newIntegrationFixture(t, integ, integrationSecret("gitlab-example", true, "token", "webhook-secret"))
	ctx, key := context.Background(), client.ObjectKeyFromObject(integ)

	f.reconcile(t, integ)
	f.childrenReady(t, integ.Name)
	f.reconcile(t, integ)
	if c := integrationCondition(t, integ, condReady); c.Status != metav1.ConditionTrue {
		t.Errorf("Ready = %+v", c)
	}
	ts, conn, srv := &dv1.TriggerSource{}, &Connection{}, &MCPServer{}
	for _, obj := range []client.Object{ts, conn, srv} {
		if err := f.c.Get(ctx, key, obj); err != nil {
			t.Fatal(err)
		}
	}
	if ts.Spec.Provider != "gitlab" || ts.Spec.Config == nil || string(ts.Spec.Config.Raw) != `{"group":"example-org"}` {
		t.Errorf("TriggerSource spec = %+v", ts.Spec)
	}
	if conn.Spec.Adapter != "apikey" || conn.Spec.BaseHost != "gitlab.com" || conn.Spec.SecretKey != "token" ||
		string(conn.Spec.Config.Raw) != `{"gitBasicUser":"git"}` {
		t.Errorf("Connection spec = %+v %s", conn.Spec, conn.Spec.Config.Raw)
	}
	wantAuth := &MCPServerAuth{Headers: []MCPServerAuthHeader{{Name: "Authorization", Prefix: "Bearer ", SecretRef: MCPServerSecretRef{Name: "gitlab-example", Key: "token"}}}}
	wantHeaders := []MCPServerHeader{{Name: "X-Gitlab-Enabled-Mcp-Server-Toolsets", Value: "core,merge_requests,work_items,repository,ci"}}
	if srv.Spec.Endpoint != "https://gitlab.com/api/v4/mcp" || srv.Spec.DisplayName != "GitLab example-org" ||
		!reflect.DeepEqual(srv.Spec.Auth, wantAuth) || !reflect.DeepEqual(srv.Spec.Headers, wantHeaders) {
		t.Errorf("MCPServer spec = %+v", srv.Spec)
	}
	if err := validateMCPServerSpec(srv.Spec, srv.Name, srv.Namespace); err != nil {
		t.Errorf("the projected MCPServer is invalid: %v", err)
	}

	// The token is identity's bot token, copied only with account linking on.
	for _, linking := range []bool{false, true} {
		integ.Spec.AccountLinking = nil
		if linking {
			integ.Spec.AccountLinking = &IntegrationAccountLinking{ClientID: "c", ClientSecretRef: ref("token")}
		}
		secrets := map[string][]byte{}
		if err := f.r.Registry.collectSecrets(ctx, integ, secrets); err != nil {
			t.Fatal(err)
		}
		if _, ok := secrets[integrationNS+".gitlab-example.bot-token"]; ok != linking {
			t.Errorf("account linking %v: copied secrets = %v", linking, secrets)
		}
	}
}

// An Atlassian integration projects an atlassian source with its site, an
// apikey connection to api.atlassian.com, and the Rovo MCP server at an
// endpoint with a query string, which passes only as the projected child.
// Identity reads the site by its cloudId.
func TestIntegrationProjectsAtlassianChildren(t *testing.T) {
	ref := func(key string) dv1.SecretKeyRef { return dv1.SecretKeyRef{Name: "atlassian-example", Key: key} }
	integ := &Integration{
		ObjectMeta: meta0(integrationNS, "atlassian-example", 0),
		Spec: IntegrationSpec{
			Provider: "atlassian",
			Atlassian: &IntegrationAtlassian{
				Site: "example-org.atlassian.net", CloudID: "0b6c1a52-7f0e-4c0b-9a55-0c0a4f1f2a11",
				APIKeyRef: ref("api-key"), WebhookSecretRef: ref("webhook-secret"),
			},
			AccountLinking: &IntegrationAccountLinking{ClientID: "c", ClientSecretRef: ref("client-secret")},
		},
	}
	f := newIntegrationFixture(t, integ, integrationSecret("atlassian-example", true, "api-key", "webhook-secret", "client-secret"))
	ctx, key := context.Background(), client.ObjectKeyFromObject(integ)

	f.reconcile(t, integ)
	f.childrenReady(t, integ.Name)
	f.reconcile(t, integ)
	if c := integrationCondition(t, integ, condReady); c.Status != metav1.ConditionTrue {
		t.Errorf("Ready = %+v", c)
	}
	ts, conn, srv := &dv1.TriggerSource{}, &Connection{}, &MCPServer{}
	for _, obj := range []client.Object{ts, conn, srv} {
		if err := f.c.Get(ctx, key, obj); err != nil {
			t.Fatal(err)
		}
	}
	if ts.Spec.Provider != "atlassian" || ts.Spec.Config == nil || string(ts.Spec.Config.Raw) != `{"cloudId":"0b6c1a52-7f0e-4c0b-9a55-0c0a4f1f2a11","site":"example-org.atlassian.net"}` {
		t.Errorf("TriggerSource spec = %+v", ts.Spec)
	}
	if conn.Spec.Adapter != "apikey" || conn.Spec.BaseHost != "api.atlassian.com" || conn.Spec.SecretKey != "api-key" {
		t.Errorf("Connection spec = %+v", conn.Spec)
	}
	wantAuth := &MCPServerAuth{Headers: []MCPServerAuthHeader{{Name: "Authorization", Prefix: "Bearer ", SecretRef: MCPServerSecretRef{Name: "atlassian-example", Key: "api-key"}}}}
	if srv.Spec.Endpoint != "https://mcp.atlassian.com/v2/mcp?tools=all" || srv.Spec.DisplayName != "Atlassian example-org.atlassian.net" ||
		!reflect.DeepEqual(srv.Spec.Auth, wantAuth) || srv.Spec.Headers != nil {
		t.Errorf("MCPServer spec = %+v", srv.Spec)
	}
	if err := validateMCPServerSpec(srv.Spec, srv.Name, srv.Namespace); err != nil {
		t.Errorf("the projected MCPServer is invalid: %v", err)
	}
	if err := checkIntegrationRules(ctx, f.c, srv); err != nil {
		t.Errorf("the projected query string is refused: %v", err)
	}
	if err := NewMCPServerAggregator(f.c, logging.NewLoggerWithOutput(io.Discard)).Sync(ctx); err != nil {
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
	if len(servers) != 1 || servers[0].Endpoint != "https://mcp.atlassian.com/v2/mcp?tools=all" || servers[0].Integration != integ.Name {
		t.Errorf("servers.json = %s", cm.Data[aggregatedMCPServersConfigMapKey])
	}

	entries := f.registry(t)
	if len(entries) != 1 || entries[0].DisplayName != "example-org.atlassian.net" || entries[0].AccountLinking == nil ||
		entries[0].AccountLinking.ExternalAccount != "0b6c1a52-7f0e-4c0b-9a55-0c0a4f1f2a11" {
		t.Errorf("registry = %+v", entries)
	}
	secrets := map[string][]byte{}
	if err := f.r.Registry.collectSecrets(ctx, integ, secrets); err != nil {
		t.Fatal(err)
	}
	if _, ok := secrets[integrationNS+".atlassian-example.bot-token"]; !ok {
		t.Errorf("copied secrets = %v", secrets)
	}
}

// Each fault names its kind and cause, and none of them writes a child.
func TestIntegrationFaults(t *testing.T) {
	tests := []struct {
		name      string
		integ     func() *Integration
		objs      []client.Object
		condition string
		reason    string
		fault     IntegrationFault
	}{
		{
			name: "plain http endpoint outside the cluster is invalid",
			integ: func() *Integration {
				i := githubIntegration()
				i.Spec.Endpoints.API = "http://ghe.example.org"
				return i
			},
			objs:      []client.Object{githubSecret()},
			condition: condAccepted, reason: reasonInvalid,
			fault: IntegrationFault{faultInvalidManifest, "Manifest is invalid", "spec.endpoints.api must be an https URL to a public host name, or a Service in namespace kora-tenant-example."},
		},
		{
			name:      "missing Secret",
			integ:     githubIntegration,
			condition: condProjected, reason: reasonSecretNotFound,
			fault: IntegrationFault{faultNeedsSetup, "Signing secret is missing", "Secret github-example-org does not exist."},
		},
		{
			name:      "missing key",
			integ:     githubIntegration,
			objs:      []client.Object{integrationSecret("github-example-org", true, "private-key.pem", "client-secret")},
			condition: condProjected, reason: reasonSecretNotFound,
			fault: IntegrationFault{faultNeedsSetup, "Signing secret is missing", "Secret github-example-org has no key webhook-secret."},
		},
		{
			name: "client secret in a Secret without the label",
			integ: func() *Integration {
				i := githubIntegration()
				i.Spec.AccountLinking.ClientSecretRef = dv1.SecretKeyRef{Name: "registry-pull", Key: ".dockerconfigjson"}
				return i
			},
			objs:      []client.Object{githubSecret(), integrationSecret("registry-pull", false, ".dockerconfigjson")},
			condition: condProjected, reason: reasonSecretNotFound,
			fault: IntegrationFault{faultNeedsSetup, "Client secret is missing", "Secret registry-pull has no label runkora.io/trigger-source=true."},
		},
		{
			name:      "endpoint Service that does not exist",
			integ:     githubWithServiceEndpoint,
			objs:      []client.Object{githubSecret()},
			condition: condAccepted, reason: reasonInvalid,
			fault: IntegrationFault{faultInvalidManifest, "Manifest is invalid", "Service fake-provider in spec.endpoints does not exist."},
		},
		{
			name:  "endpoint Service of type ExternalName",
			integ: githubWithServiceEndpoint,
			objs: []client.Object{githubSecret(), &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{Namespace: integrationNS, Name: "fake-provider"},
				Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeExternalName, ExternalName: "kora-identity.kora-system.svc.cluster.local"},
			}},
			condition: condAccepted, reason: reasonInvalid,
			fault: IntegrationFault{faultInvalidManifest, "Manifest is invalid", "Service fake-provider in spec.endpoints is not of type ClusterIP."},
		},
		{
			name:  "endpoint Service without a selector",
			integ: githubWithServiceEndpoint,
			objs: []client.Object{githubSecret(), &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{Namespace: integrationNS, Name: "fake-provider"},
				Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP, ClusterIP: "10.43.0.7"},
			}},
			condition: condAccepted, reason: reasonInvalid,
			fault: IntegrationFault{faultInvalidManifest, "Manifest is invalid", "Service fake-provider in spec.endpoints has no selector."},
		},
		{
			name:  "headless endpoint Service",
			integ: githubWithServiceEndpoint,
			objs: []client.Object{githubSecret(), func() *corev1.Service {
				svc := integrationService("fake-provider", corev1.ClusterIPNone)
				return svc
			}()},
			condition: condAccepted, reason: reasonInvalid,
			fault: IntegrationFault{faultInvalidManifest, "Manifest is invalid", "Service fake-provider in spec.endpoints has no cluster IP."},
		},
		{
			name: "namespace of no tenant",
			integ: func() *Integration {
				i := githubIntegration()
				i.Namespace = "elsewhere"
				return i
			},
			condition: condAccepted, reason: reasonUnknownTenant,
			fault: IntegrationFault{faultInvalidManifest, "Tenant is unknown", `Namespace "elsewhere" belongs to no active tenant.`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			integ := tt.integ()
			f := newIntegrationFixture(t, append(tt.objs, integ)...)
			f.reconcile(t, integ)
			if c := integrationCondition(t, integ, tt.condition); c.Status != metav1.ConditionFalse || c.Reason != tt.reason || c.Message != tt.fault.Message {
				t.Errorf("%s = %+v", tt.condition, c)
			}
			if c := integrationCondition(t, integ, condReady); c.Status != metav1.ConditionFalse {
				t.Errorf("Ready = %+v", c)
			}
			if integ.Status.Fault == nil || *integ.Status.Fault != tt.fault {
				t.Errorf("fault = %+v, want %+v", integ.Status.Fault, tt.fault)
			}
			if len(integ.Status.EndpointPins) != 0 {
				t.Errorf("endpoint pins = %v, want none", integ.Status.EndpointPins)
			}
			list := &dv1.TriggerSourceList{}
			if err := f.c.List(context.Background(), list); err != nil || len(list.Items) != 0 {
				t.Errorf("TriggerSources = %d (%v), want none", len(list.Items), err)
			}
			// No fault copies a value into the Secret identity mounts.
			copied := &corev1.Secret{}
			if err := f.c.Get(context.Background(), client.ObjectKey{Namespace: systemNamespace, Name: integrationSecretsName}, copied); err != nil && !isNotFound(err) {
				t.Fatal(err)
			}
			for key, value := range copied.Data {
				if string(value) == "value-of-.dockerconfigjson" {
					t.Errorf("an unlabeled Secret was copied under %s", key)
				}
			}
		})
	}
}

// An invalid spec leaves the children holding the last accepted spec.
func TestIntegrationInvalidSpecKeepsChildren(t *testing.T) {
	integ := githubIntegration()
	f := newIntegrationFixture(t, integ, githubSecret())
	ctx := context.Background()
	f.reconcile(t, integ)
	f.childrenReady(t, integ.Name)
	f.reconcile(t, integ)

	integ.Spec.GitHub.AppID = "not-a-number"
	integ.Spec.GitHub.Owner = "other-org"
	if err := f.c.Update(ctx, integ); err != nil {
		t.Fatal(err)
	}
	f.reconcile(t, integ)
	if c := integrationCondition(t, integ, condAccepted); c.Reason != reasonInvalid {
		t.Errorf("Accepted = %+v", c)
	}
	if c := integrationCondition(t, integ, condProjected); c.Status != metav1.ConditionTrue {
		t.Errorf("Projected = %+v, want the earlier true condition", c)
	}
	conn := &Connection{}
	if err := f.c.Get(ctx, client.ObjectKeyFromObject(integ), conn); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(conn.Spec.Config.Raw), `"owner":"example-org"`) {
		t.Errorf("Connection config changed: %s", conn.Spec.Config.Raw)
	}
}

// The registry lists each served Integration with its children, fault and
// sign-in client, and the Secret holds the values only identity reads.
func TestIntegrationRegistry(t *testing.T) {
	gh, sl := githubIntegration(), slackIntegration()
	stray := githubIntegration()
	stray.Namespace, stray.UID = "elsewhere", "elsewhere/github-example-org"
	f := newIntegrationFixture(t, gh, sl, stray, githubSecret(), integrationSecret("slack-engineering", true, "signing-secret", "bot-token"))
	f.reconcile(t, gh)
	f.childrenReady(t, gh.Name)
	f.reconcile(t, gh)
	f.reconcile(t, sl)
	f.reconcile(t, stray)

	entries := f.registry(t)
	if len(entries) != 2 || entries[0].Name != gh.Name || entries[1].Name != sl.Name {
		t.Fatalf("entries = %+v, want the two served integrations by name", entries)
	}
	g := entries[0]
	wantLinking := integrationAccountLinking{
		ClientID: "Iv1.0123", ExternalAccount: "example-org",
		AuthorizeURL: "https://github.com/login/oauth/authorize", TokenURL: "https://github.com/login/oauth/access_token",
		APIURL: "https://ghe.example.org/api/v3",
	}
	if g.TenantID != "example" || g.UID != string(gh.UID) || g.Provider != "github" || g.DisplayName != "example-org" ||
		g.Repository != "github.com/example-org/platform-config" || g.TriggerSource != gh.Name || g.Connection != gh.Name || g.MCPServer != gh.Name ||
		g.WebhookPath != "/api/v1/webhooks/src-1" || g.ReadySince == nil || g.Fault != nil || g.AccountLinking == nil || *g.AccountLinking != wantLinking {
		t.Errorf("github entry = %+v linking = %+v", g, g.AccountLinking)
	}
	if !g.Feedback || g.APIURL != "https://ghe.example.org/api/v3" {
		t.Errorf("github feedback = %v api_url = %q, want feedback on and the declared API", g.Feedback, g.APIURL)
	}
	s := entries[1]
	if s.DisplayName != "Engineering" || s.ReadySince != nil || s.Fault == nil || s.Fault.Kind != faultNeedsSetup || s.Fault.Reason != "Client secret is missing" ||
		s.AccountLinking == nil || !s.AccountLinking.EmailMatching || s.AccountLinking.ExternalAccount != "T04E8R1LP" ||
		s.AccountLinking.TokenURL != "https://slack.com/api/oauth.v2.access" || s.AccountLinking.APIURL != "https://slack.com/api" {
		t.Errorf("slack entry = %+v linking = %+v", s, s.AccountLinking)
	}

	secret := &corev1.Secret{}
	if err := f.c.Get(context.Background(), client.ObjectKey{Namespace: systemNamespace, Name: integrationSecretsName}, secret); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"kora-tenant-example.github-example-org.client-secret": "value-of-client-secret",
		"kora-tenant-example.slack-engineering.bot-token":      "value-of-bot-token",
	}
	if len(secret.Data) != len(want) {
		t.Errorf("secret keys = %v", secret.Data)
	}
	for k, v := range want {
		if string(secret.Data[k]) != v {
			t.Errorf("secret[%s] = %q, want %q", k, secret.Data[k], v)
		}
	}

	if err := f.c.Delete(context.Background(), gh); err != nil {
		t.Fatal(err)
	}
	if _, err := f.r.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(gh)}); err != nil {
		t.Fatal(err)
	}
	if entries := f.registry(t); len(entries) != 1 || entries[0].Name != sl.Name {
		t.Errorf("entries after delete = %+v", entries)
	}
}

// spec.feedback.enabled defaults to true, false turns feedback off, and a
// provider with no Feedback never has it.
func TestIntegrationEntryFeedback(t *testing.T) {
	github, _ := integrations.ByProvider("github")
	gh := githubIntegration()
	if e := integrationEntry("example", gh, github); !e.Feedback || e.FeedbackAuthor != gh.Spec.GitHub.AppID || e.FeedbackAuthor == "" {
		t.Errorf("entry feedback %v author %q, want on with the App id", e.Feedback, e.FeedbackAuthor)
	}
	off := false
	gh.Spec.Feedback = &IntegrationFeedback{Enabled: &off}
	if e := integrationEntry("example", gh, github); e.Feedback {
		t.Error("feedback.enabled false left feedback on")
	}
	gh.Spec.Feedback = nil
	if e := integrationEntry("example", gh, integrations.Definition{Provider: "github", Validator: github.Validator}); e.Feedback {
		t.Error("a provider with no Feedback has feedback on")
	}
}

// A Trigger that names an Integration resolves through the integration's
// projected TriggerSource, and reports the integration while it is not ready.
func TestTriggerResolvesIntegration(t *testing.T) {
	ns := "kora-tenant-acme"
	integ := &Integration{ObjectMeta: meta0(ns, "github-example-org", 0), Spec: IntegrationSpec{Provider: "github"}}
	integ.Status.Children.TriggerSource = "github-example-org"
	src := &dv1.TriggerSource{ObjectMeta: meta0(ns, "github-example-org", 0)}
	agent := &dv1.Agent{ObjectMeta: meta0(ns, "a", 0), Status: readyStatus("a1")}
	trig := &dv1.Trigger{ObjectMeta: meta0(ns, "t", 0), Spec: dv1.TriggerSpec{
		Kind: "webhook", Integration: "github-example-org", EventType: "push", Agent: "a", PromptTemplate: "p",
	}}
	missing := &dv1.Trigger{ObjectMeta: meta0(ns, "t2", 0), Spec: dv1.TriggerSpec{
		Kind: "webhook", Integration: "ghost", EventType: "push", Agent: "a", PromptTemplate: "p",
	}}
	h := newHarness(t, integ, src, agent, trig, missing)

	h.reconcile(t, declarative.KindTriggers, trig)
	if c := declaredCondition(t, trig, condResolvedRefs); c.Reason != reasonRefNotFound || c.Message != `Integration "github-example-org" not found or not Ready.` {
		t.Errorf("ResolvedRefs before the source is Ready = %+v", c)
	}
	h.reconcile(t, declarative.KindTriggers, missing)
	if c := declaredCondition(t, missing, condResolvedRefs); c.Message != `Integration "ghost" not found or not Ready.` {
		t.Errorf("ResolvedRefs for an unknown integration = %+v", c)
	}
	if n := len(h.clients["triggers"].applied); n != 0 {
		t.Fatalf("applied %d triggers before the integration is ready", n)
	}

	src.Status = dv1.TriggerSourceStatus{Status: readyStatus("s1")}
	if err := h.c.Status().Update(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	h.reconcile(t, declarative.KindTriggers, trig)
	item := h.clients["triggers"].last(t)
	var sent dv1.TriggerSpec
	if err := json.Unmarshal(item.Spec, &sent); err != nil {
		t.Fatal(err)
	}
	if item.Refs["source/github-example-org"] != "s1" || sent.Source != "github-example-org" || sent.Integration != "" {
		t.Errorf("refs = %v, sent source %q integration %q", item.Refs, sent.Source, sent.Integration)
	}
	if c := declaredCondition(t, trig, condReady); c.Status != metav1.ConditionTrue {
		t.Errorf("Ready = %+v", c)
	}
	// The resource keeps the field the admin wrote.
	if trig.Spec.Integration != "github-example-org" || trig.Spec.Source != "" {
		t.Errorf("trigger spec changed: %+v", trig.Spec)
	}
}

// A foreign resource that takes a child's name is dropped from status, and
// an MCPServer the Integration does not own survives tools.enabled false.
func TestIntegrationLeavesForeignResources(t *testing.T) {
	integ := githubIntegration()
	f := newIntegrationFixture(t, integ, githubSecret())
	ctx, key := context.Background(), client.ObjectKeyFromObject(integ)
	f.reconcile(t, integ)
	f.childrenReady(t, integ.Name)
	f.reconcile(t, integ)

	// The owned TriggerSource and MCPServer are replaced by foreign ones of the same name.
	for _, owned := range []client.Object{&dv1.TriggerSource{}, &MCPServer{}} {
		if err := f.c.Get(ctx, key, owned); err != nil {
			t.Fatal(err)
		}
		if err := f.c.Delete(ctx, owned); err != nil {
			t.Fatal(err)
		}
	}
	meta := metav1.ObjectMeta{Namespace: integrationNS, Name: integ.Name}
	foreign := &dv1.TriggerSource{ObjectMeta: meta, Spec: dv1.TriggerSourceSpec{Provider: "generic"}}
	foreignSrv := &MCPServer{ObjectMeta: meta, Spec: MCPServerSpec{Endpoint: "https://other.example.org/mcp"}}
	for _, obj := range []client.Object{foreign, foreignSrv} {
		if err := f.c.Create(ctx, obj); err != nil {
			t.Fatal(err)
		}
	}
	foreign.Status = dv1.TriggerSourceStatus{Status: readyStatus("foreign"), WebhookPath: "/api/v1/webhooks/foreign"}
	if err := f.c.Status().Update(ctx, foreign); err != nil {
		t.Fatal(err)
	}

	f.reconcile(t, integ)
	if c := integrationCondition(t, integ, condProjected); c.Reason != reasonNameConflict {
		t.Errorf("Projected = %+v", c)
	}
	if integ.Status.Children.TriggerSource != "" || integ.Status.WebhookPath != "" {
		t.Errorf("status still names the foreign TriggerSource: %+v", integ.Status)
	}
	if e := f.registry(t)[0]; e.TriggerSource != "" || e.WebhookPath != "" {
		t.Errorf("registry still names the foreign TriggerSource: %+v", e)
	}

	if err := f.c.Delete(ctx, foreign); err != nil {
		t.Fatal(err)
	}
	off := false
	integ.Spec.Tools = &IntegrationTools{Enabled: &off}
	if err := f.c.Update(ctx, integ); err != nil {
		t.Fatal(err)
	}
	f.reconcile(t, integ)
	if err := f.c.Get(ctx, key, &MCPServer{}); err != nil {
		t.Errorf("the foreign MCPServer was removed: %v", err)
	}
}

// A deleted Integration that waits on a finalizer writes no child again.
func TestIntegrationTerminatingWritesNothing(t *testing.T) {
	integ := githubIntegration()
	integ.Finalizers = []string{metav1.FinalizerDeleteDependents}
	f := newIntegrationFixture(t, integ, githubSecret())
	ctx, key := context.Background(), client.ObjectKeyFromObject(integ)
	f.reconcile(t, integ)

	if err := f.c.Delete(ctx, integ); err != nil {
		t.Fatal(err)
	}
	ts := &dv1.TriggerSource{}
	if err := f.c.Get(ctx, key, ts); err != nil {
		t.Fatal(err)
	}
	if err := f.c.Delete(ctx, ts); err != nil {
		t.Fatal(err)
	}
	f.reconcile(t, integ)
	if err := f.c.Get(ctx, key, &dv1.TriggerSource{}); !isNotFound(err) || err == nil {
		t.Errorf("TriggerSource get = %v, want it to stay deleted", err)
	}
	if entries := f.registry(t); len(entries) != 0 {
		t.Errorf("registry lists a terminating Integration: %+v", entries)
	}
}

// A Service that stops being a plain ClusterIP Service loses its pin, and the
// registry stops publishing the sign-in client that names it.
func TestIntegrationUnpinsARetypedService(t *testing.T) {
	integ := githubWithServiceEndpoint()
	svc := integrationService("fake-provider", "10.43.0.7")
	f := newIntegrationFixture(t, integ, githubSecret(), svc)
	ctx := context.Background()
	f.reconcile(t, integ)
	if pins := integ.Status.EndpointPins; pins["fake-provider.kora-tenant-example.svc"] != "10.43.0.7" {
		t.Fatalf("endpoint pins = %v", pins)
	}
	if e := f.registry(t)[0]; e.AccountLinking == nil || e.AccountLinking.TokenURL != "http://fake-provider.kora-tenant-example.svc:8080/token" {
		t.Fatalf("registry entry = %+v", e)
	}

	svc.Spec.Selector = nil
	if err := f.c.Update(ctx, svc); err != nil {
		t.Fatal(err)
	}
	f.reconcile(t, integ)
	if c := integrationCondition(t, integ, condAccepted); c.Reason != reasonInvalid || c.Message != "Service fake-provider in spec.endpoints has no selector." {
		t.Errorf("Accepted = %+v", c)
	}
	e := f.registry(t)[0]
	if len(integ.Status.EndpointPins) != 0 || len(e.EndpointPins) != 0 || e.AccountLinking != nil {
		t.Errorf("pins = %v, registry pins = %v, account linking = %+v", integ.Status.EndpointPins, e.EndpointPins, e.AccountLinking)
	}
	secret := &corev1.Secret{}
	if err := f.c.Get(ctx, client.ObjectKey{Namespace: systemNamespace, Name: integrationSecretsName}, secret); err != nil {
		t.Fatal(err)
	}
	if len(secret.Data) != 0 {
		t.Errorf("secret keys = %v, want none for a refused spec", secret.Data)
	}
}

// A default install accepts a Service of the namespace as the MCP endpoint
// only. The API and sign-in endpoints need the install's setting.
func TestIntegrationInNamespaceProviderEndpointsNeedTheSetting(t *testing.T) {
	for _, field := range []string{"api", "oauthAuthorize", "oauthToken"} {
		t.Run(field, func(t *testing.T) {
			integ := githubIntegration()
			const service = "http://fake-provider.kora-tenant-example.svc:8080/x"
			switch field {
			case "api":
				integ.Spec.Endpoints.API = service
			case "oauthAuthorize":
				integ.Spec.Endpoints.OAuthAuthorize = service
			case "oauthToken":
				integ.Spec.Endpoints.OAuthToken = service
			}
			f := newIntegrationFixture(t, integ, githubSecret(), integrationService("fake-provider", "10.43.0.7"))
			f.r.AllowInNamespaceProviderEndpoints = false
			f.reconcile(t, integ)
			want := "spec.endpoints." + field + " names a Service of the namespace. The install allows that only with integrations.allowInNamespaceProviderEndpoints."
			if c := integrationCondition(t, integ, condAccepted); c.Reason != reasonInvalid || c.Message != want {
				t.Errorf("Accepted = %+v", c)
			}
			if integ.Status.Fault == nil || integ.Status.Fault.Kind != faultInvalidManifest || len(integ.Status.EndpointPins) != 0 {
				t.Errorf("status = %+v", integ.Status)
			}
			if e := f.registry(t)[0]; e.AccountLinking != nil {
				t.Errorf("the registry publishes the sign-in client: %+v", e.AccountLinking)
			}
		})
	}

	integ := githubIntegration()
	integ.Spec.Endpoints.MCP = "http://fake-provider.kora-tenant-example.svc:8080/mcp"
	f := newIntegrationFixture(t, integ, githubSecret(), integrationService("fake-provider", "10.43.0.7"))
	f.r.AllowInNamespaceProviderEndpoints = false
	f.reconcile(t, integ)
	if c := integrationCondition(t, integ, condAccepted); c.Status != metav1.ConditionTrue {
		t.Errorf("Accepted with an in-namespace MCP endpoint = %+v", c)
	}
	if pins := integ.Status.EndpointPins; pins["fake-provider.kora-tenant-example.svc"] != "10.43.0.7" {
		t.Errorf("endpoint pins = %v", pins)
	}
}
