package operator

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	admissionv1 "k8s.io/api/admission/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

const connTestNS = "kora-tenant-acme"

var connTestEpoch = time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)

// testConnection builds a Connection created age minutes after connTestEpoch.
// A github_app connection carries the controller reference of the Integration
// that projects it.
func testConnection(name, adapter, baseHost, owner string, age int) *Connection {
	c := standaloneTestConnection(name, adapter, baseHost, owner, age)
	if adapter == "github_app" || adapter == "slack_bot" {
		yes := true
		c.OwnerReferences = []metav1.OwnerReference{{APIVersion: GroupVersion.String(), Kind: "Integration", Name: name, UID: "uid-" + types.UID(name), Controller: &yes}}
	}
	return c
}

// standaloneTestConnection builds a Connection no Integration controls.
func standaloneTestConnection(name, adapter, baseHost, owner string, age int) *Connection {
	cfg := map[string]any{"app_id": "1", "installation_id": 1}
	if owner != "" {
		cfg["owner"] = owner
	}
	raw, _ := json.Marshal(cfg)
	return &Connection{
		TypeMeta: metav1.TypeMeta{APIVersion: GroupVersion.String(), Kind: "Connection"},
		ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: connTestNS,
			CreationTimestamp: metav1.NewTime(connTestEpoch.Add(time.Duration(age) * time.Minute)),
		},
		Spec: ConnectionSpec{Adapter: adapter, BaseHost: baseHost, SecretRef: name, Config: runtime.RawExtension{Raw: raw}},
	}
}

// connectionRequest builds an admission request. A non-nil old makes it an UPDATE.
func connectionRequest(t *testing.T, conn, old *Connection) admission.Request {
	t.Helper()
	encode := func(c *Connection) runtime.RawExtension {
		raw, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		return runtime.RawExtension{Raw: raw}
	}
	req := admissionv1.AdmissionRequest{Operation: admissionv1.Create, Namespace: connTestNS, Object: encode(conn)}
	if old != nil {
		req.Operation, req.OldObject = admissionv1.Update, encode(old)
	}
	return admission.Request{AdmissionRequest: req}
}

func TestConnectionValidator(t *testing.T) {
	existingGitHub := testConnection("contoso-github", "github_app", "github.com", "contoso", 0)
	existingKube := testConnection("prod-cluster", "kubernetes", "k8s.example:443", "", 0)
	laterDup := testConnection("later-dup", "github_app", "github.com", "contoso", 5)
	labeled := testConnection("later-dup", "github_app", "github.com", "contoso", 5)
	labeled.Labels = map[string]string{"team": "platform"}
	generated := testConnection("", "github_app", "github.com", "contoso", 5)
	generated.GenerateName = "github-"

	tests := []struct {
		name        string
		conn, old   *Connection
		existing    []client.Object
		wantAllowed bool
		wantNamed   string
	}{
		{"github same owner rejected", testConnection("dup", "github_app", "github.com", "Contoso", 5), nil, []client.Object{existingGitHub}, false, "contoso-github"},
		{"github missing owner rejected", testConnection("no-owner", "github_app", "github.com", "", 5), nil, []client.Object{existingGitHub}, false, "contoso-github"},
		{"github distinct owner allowed", testConnection("fabrikam-github", "github_app", "github.com", "fabrikam", 5), nil, []client.Object{existingGitHub}, true, ""},
		{"kubernetes same host rejected", testConnection("prod-cluster-2", "kubernetes", "K8S.example:443", "", 5), nil, []client.Object{existingKube}, false, "prod-cluster"},
		{"kubernetes distinct host allowed", testConnection("staging-cluster", "kubernetes", "staging.example:443", "", 5), nil, []client.Object{existingKube}, true, ""},
		{"generateName create rejected with its prefix", generated, nil, []client.Object{existingGitHub}, false, "contoso-github"},
		{"update keeping an existing conflict allowed", labeled, laterDup, []client.Object{existingGitHub, laterDup}, true, ""},
		{"update of the earlier connection keeping its conflict allowed", existingGitHub, existingGitHub, []client.Object{existingGitHub, laterDup}, true, ""},
		{"update introducing a conflict with a later connection rejected", testConnection("prod-cluster", "kubernetes", "b.example:443", "", 0), existingKube, []client.Object{existingKube, testConnection("b-cluster", "kubernetes", "b.example:443", "", 5)}, false, "b-cluster"},
		{"update dropping the owner rejected", testConnection("fabrikam-github", "github_app", "github.com", "", 5), testConnection("fabrikam-github", "github_app", "github.com", "fabrikam", 5), []client.Object{existingGitHub}, false, "contoso-github"},
		{"standalone github connection of the same owner does not conflict", testConnection("contoso", "github_app", "github.com", "contoso", 5), nil, []client.Object{standaloneTestConnection("old-github", "github_app", "github.com", "contoso", 0)}, true, ""},
		{"update compared with itself allowed", testConnection("contoso-github", "github_app", "github.com", "", 0), existingGitHub, []client.Object{existingGitHub}, true, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := fake.NewClientBuilder().WithScheme(NewScheme()).WithObjects(tc.existing...).Build()
			v := &ConnectionValidator{Client: c, Decoder: admission.NewDecoder(NewScheme())}
			resp := v.Handle(context.Background(), connectionRequest(t, tc.conn, tc.old))
			if resp.Allowed != tc.wantAllowed {
				t.Fatalf("allowed = %v, want %v (%s)", resp.Allowed, tc.wantAllowed, resp.Result.Message)
			}
			if tc.wantNamed != "" && !strings.Contains(resp.Result.Message, `existing connection "`+tc.wantNamed+`"`) {
				t.Errorf("message %q does not cite %q", resp.Result.Message, tc.wantNamed)
			}
			if tc.conn.GenerateName != "" && !strings.Contains(resp.Result.Message, `"github-"`) {
				t.Errorf("message %q does not cite the generateName prefix", resp.Result.Message)
			}
		})
	}
}

func TestConnectionAggregator_KeepsEarlierOfConflictingConnections(t *testing.T) {
	objs := []client.Object{
		testConnection("b-later-dup", "github_app", "github.com", "contoso", 5),
		// A GitHub App connection no Integration controls is left out, whatever its age.
		standaloneTestConnection("a-standalone-github", "github_app", "github.com", "northwind", 0),
		standaloneTestConnection("apikey-registry", "apikey", "registry.example.com", "", 4),
		// A Slack bot connection is part of an Integration only, and two serve no common host.
		standaloneTestConnection("a-standalone-slack", "slack_bot", "", "", 0),
		testConnection("slack-engineering", "slack_bot", "", "", 6),
		testConnection("slack-support", "slack_bot", "", "", 7),
		testConnection("contoso-github", "github_app", "github.com", "contoso", 0),
		testConnection("fabrikam-github", "github_app", "github.com", "fabrikam", 3),
		testConnection("a-same-time", "kubernetes", "k8s.example:443", "", 1),
		testConnection("b-same-time", "kubernetes", "k8s.example:443", "", 1),
		testConnection("staging-no-secret", "kubernetes", "staging.example:443", "", 2),
	}
	for _, o := range objs {
		if o.GetName() == "staging-no-secret" {
			continue
		}
		objs = append(objs, &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: o.GetName(), Namespace: connTestNS},
			Data:       map[string][]byte{"key": []byte("material")},
		})
	}
	c := fake.NewClientBuilder().WithScheme(NewScheme()).WithObjects(objs...).Build()
	a := NewConnectionAggregator(c, logging.NewLoggerWithOutput(io.Discard))

	entries, _, err := a.collect(context.Background(), []KoraTenant{{ObjectMeta: metav1.ObjectMeta{Name: "acme"}}})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name)
	}
	if got, want := strings.Join(names, ","), "a-same-time,apikey-registry,contoso-github,fabrikam-github,slack-engineering,slack-support"; got != want {
		t.Errorf("rendered %s, want %s", got, want)
	}

	// The earlier connection still wins while its Secret is missing.
	later := testConnection("staging-later", "kubernetes", "staging.example:443", "", 9)
	laterSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: later.Name, Namespace: connTestNS},
		Data:       map[string][]byte{"key": []byte("material")},
	}
	for _, o := range []client.Object{later, laterSecret} {
		if err := c.Create(context.Background(), o); err != nil {
			t.Fatal(err)
		}
	}
	entries, _, err = a.collect(context.Background(), []KoraTenant{{ObjectMeta: metav1.ObjectMeta{Name: "acme"}}})
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	names = names[:0]
	for _, e := range entries {
		names = append(names, e.Name)
	}
	if got, want := strings.Join(names, ","), "a-same-time,apikey-registry,contoso-github,fabrikam-github,slack-engineering,slack-support"; got != want {
		t.Errorf("rendered %s, want %s", got, want)
	}
}

func TestConnectionValidator_APIKeyConfig(t *testing.T) {
	apikey := func(config string) *Connection {
		c := testConnection("npm", "apikey", "registry.example.com", "", 0)
		c.Spec.Config = runtime.RawExtension{}
		if config != "" {
			c.Spec.Config.Raw = []byte(config)
		}
		return c
	}
	other := testConnection("npm-gh", "github_app", "github.com", "contoso", 0)
	other.Spec.Config = runtime.RawExtension{Raw: []byte(`{"placeholderEnv":"bad name"}`)}
	noConfig := apikey("")
	tests := []struct {
		name        string
		conn        *Connection
		wantAllowed bool
	}{
		{"valid name", apikey(`{"placeholderEnv":"NPM_TOKEN"}`), true},
		{"leading underscore and digits", apikey(`{"placeholderEnv":"_A1"}`), true},
		{"key absent", apikey(`{"headers":[{"name":"x-api-key"}]}`), true},
		{"no config", noConfig, true},
		{"empty object", apikey(`{}`), true},
		{"space in name", apikey(`{"placeholderEnv":"bad name"}`), false},
		{"lower case is a valid runtime name", apikey(`{"placeholderEnv":"npm_token"}`), true},
		{"max length", apikey(`{"placeholderEnv":"` + strings.Repeat("A", 128) + `"}`), true},
		{"over length", apikey(`{"placeholderEnv":"` + strings.Repeat("A", 129) + `"}`), false},
		{"PATH", apikey(`{"placeholderEnv":"PATH"}`), false},
		{"lower case path", apikey(`{"placeholderEnv":"path"}`), false},
		{"LD_PRELOAD", apikey(`{"placeholderEnv":"LD_PRELOAD"}`), false},
		{"DYLD_ prefix", apikey(`{"placeholderEnv":"DYLD_INSERT_LIBRARIES"}`), false},
		{"KORA_ prefix", apikey(`{"placeholderEnv":"KORA_TOKEN"}`), false},
		{"lower case kora prefix", apikey(`{"placeholderEnv":"kora_token"}`), false},
		{"KUBECONFIG", apikey(`{"placeholderEnv":"KUBECONFIG"}`), false},
		{"leading digit", apikey(`{"placeholderEnv":"1TOKEN"}`), false},
		{"empty string", apikey(`{"placeholderEnv":""}`), false},
		{"non-string", apikey(`{"placeholderEnv":5}`), false},
		{"null", apikey(`{"placeholderEnv":null}`), false},
		{"two headers", apikey(`{"headers":[{"name":"Authorization","prefix":"Bearer "},{"name":"x-api-key"}]}`), true},
		{"reserved header", apikey(`{"headers":[{"name":"Host"}]}`), false},
		{"invalid header name", apikey(`{"headers":[{"name":"bad name"}]}`), false},
		{"duplicate header", apikey(`{"headers":[{"name":"X-Key"},{"name":"x-key"}]}`), false},
		{"empty headers list", apikey(`{"headers":[]}`), false},
		{"nine headers", apikey(`{"headers":[` + strings.TrimSuffix(strings.Repeat(`{"name":"X-K"},`, 9), ",") + `]}`), false},
		{"over-long prefix", apikey(`{"headers":[{"name":"X-Key","prefix":"` + strings.Repeat("p", 257) + `"}]}`), false},
		{"unknown key", apikey(`{"header":"X-Token"}`), false},
		{"other adapter not checked", other, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := fake.NewClientBuilder().WithScheme(NewScheme()).Build()
			v := &ConnectionValidator{Client: c, Decoder: admission.NewDecoder(NewScheme())}
			resp := v.Handle(context.Background(), connectionRequest(t, tc.conn, nil))
			if resp.Allowed != tc.wantAllowed {
				t.Fatalf("allowed = %v, want %v (%v)", resp.Allowed, tc.wantAllowed, resp.Result)
			}
			if !tc.wantAllowed && !strings.Contains(resp.Result.Message, "apikey connections") {
				t.Errorf("message %q does not cite apikey connections", resp.Result.Message)
			}
		})
	}
}
