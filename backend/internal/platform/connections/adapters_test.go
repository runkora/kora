package connections

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// TestActionNames locks the grantable action vocabulary. These names are
// published to the policy service and offered in the connector picker, so a
// change here must be a conscious vocabulary change, not an accident.
func TestActionNames(t *testing.T) {
	cases := map[string][]string{
		// Categories of GitHub App permissions since
		// docs/adr/2026-11-15-github-connector-route-coverage.md.
		AdapterGitHubApp: {
			"metadata:read",
			"contents:read", "contents:write",
			"workflows:write",
			"issues:read", "issues:write",
			"pulls:read", "pulls:write",
			"ci:read", "ci:write",
			"deployments:read", "deployments:write",
			"security:read", "security:write",
			"secrets:read", "secrets:write",
			"admin:read", "admin:write",
			"members:read", "members:write",
			"org_projects:read", "org_projects:write",
		},
		AdapterKubernetesBearer: {
			"workloads:read", "workloads:write",
			"config:read", "config:write",
			"secrets:read", "secrets:write",
			"networking:read", "networking:write",
			"storage:read", "storage:write",
			"rbac:read", "rbac:write",
			"cluster:read", "cluster:write",
		},
		AdapterAPIKey:     {"read", "write"},
		"unknown_adapter": {},
	}
	for adapter, want := range cases {
		got := ActionNames(adapter)
		if !slices.Equal(got, want) {
			t.Errorf("ActionNames(%q) = %v, want %v", adapter, got, want)
		}
	}
}

// TestActions_NonNil guards the JSON contract: an unknown adapter yields an
// empty, non-nil slice so it serializes as [] rather than null.
func TestActions_NonNil(t *testing.T) {
	if got := Actions("unknown_adapter"); got == nil {
		t.Fatal("Actions(unknown) returned nil; want non-nil empty slice")
	}
	if got := ActionNames("unknown_adapter"); got == nil {
		t.Fatal("ActionNames(unknown) returned nil; want non-nil empty slice")
	}
}

// TestEgressHosts_GitHub locks the host family a GitHub connector auto-allows.
// TestBaselineActions locks the scopes every attachment of an adapter gets
// unqualified: the probes its clients make before any real request. A
// Kubernetes agent without cluster:read cannot run kubectl discovery, and
// cannot read events (#1369).
func TestBaselineActions(t *testing.T) {
	cases := map[string][]string{
		AdapterGitHubApp:        {ActionGitHubMetadataRead},
		AdapterKubernetesBearer: {ActionClusterRead},
		AdapterAPIKey:           {},
		AdapterSlackBot:         {},
		"unknown":               {},
	}
	for adapter, want := range cases {
		if got := BaselineActions(adapter); !slices.Equal(got, want) {
			t.Errorf("BaselineActions(%q) = %v, want %v", adapter, got, want)
		}
	}
}

func TestEgressHosts_GitHub(t *testing.T) {
	saas := []string{"github.com", "api.github.com", "uploads.github.com", "codeload.github.com", "*.githubusercontent.com"}

	if got := EgressHosts(AdapterGitHubApp, "github.com"); !slices.Equal(got, saas) {
		t.Errorf("EgressHosts(github_app, github.com) = %v, want %v", got, saas)
	}
	// An empty base host defaults to the SaaS family.
	if got := EgressHosts(AdapterGitHubApp, ""); !slices.Equal(got, saas) {
		t.Errorf("EgressHosts(github_app, \"\") = %v, want %v", got, saas)
	}
	// GitHub Enterprise: the appliance serves git + API + uploads on one host.
	if got := EgressHosts(AdapterGitHubApp, "github.acme.com"); !slices.Equal(got, []string{"github.acme.com"}) {
		t.Errorf("EgressHosts(github_app, github.acme.com) = %v, want [github.acme.com]", got)
	}
}

// TestEgressHosts_Unknown returns nil for an adapter with no metadata entry.
func TestEgressHosts_Unknown(t *testing.T) {
	if got := EgressHosts("unknown_adapter", "example.com"); got != nil {
		t.Errorf("EgressHosts(unknown, example.com) = %v, want nil", got)
	}
}

// TestEgressHosts_KubernetesBearer locks that a cluster connection serves
// exactly its own declared host, no host family the way GitHub's does, and
// that the PORT IS STRIPPED. An egress scope names a host, never a host:port:
// the grant path rejects a host segment containing ":" (it reserves the colon
// for IPv6 literals), and the rego matcher compares against the CONNECT
// :authority with the port already removed. Returning "host:6443" here yielded
// "egress:host:6443:connect": ungrantable, and unmatchable even if granted.
// which made every kubernetes connection unusable by any agent.
func TestEgressHosts_KubernetesBearer(t *testing.T) {
	want := []string{"k8s.acme.internal"}
	if got := EgressHosts(AdapterKubernetesBearer, "k8s.acme.internal:6443"); !slices.Equal(got, want) {
		t.Errorf("EgressHosts(kubernetes, k8s.acme.internal:6443) = %v, want %v", got, want)
	}
	// A baseHost with no port is returned unchanged.
	if got := EgressHosts(AdapterKubernetesBearer, "k8s.acme.internal"); !slices.Equal(got, want) {
		t.Errorf("EgressHosts(kubernetes, k8s.acme.internal) = %v, want %v", got, want)
	}
	// Mixed case is lowercased: EKS endpoints are upper-case, and the rego
	// lowercases the CONNECT host before matching.
	if got := EgressHosts(AdapterKubernetesBearer, "ABC123.gr7.ap-southeast-2.eks.amazonaws.com:443"); !slices.Equal(got, []string{"abc123.gr7.ap-southeast-2.eks.amazonaws.com"}) {
		t.Errorf("EgressHosts(kubernetes, mixed-case EKS host) = %v, want lowercased and port-stripped", got)
	}
	if got := EgressHosts(AdapterKubernetesBearer, ""); got != nil {
		t.Errorf("EgressHosts(kubernetes, \"\") = %v, want nil", got)
	}
}

// TestEgressHosts_PortStrippedIsGrantable locks the invariant that actually
// broke: every host EgressHosts returns must be usable as the host segment of
// an "egress:<host>:connect" scope, i.e. contain no colon. The policy service's
// isStructurallyValidEgressScope enforces this at grant time; this test is the
// same rule applied at the source.
func TestEgressHosts_PortStrippedIsGrantable(t *testing.T) {
	cases := map[string]string{
		AdapterKubernetesBearer: "cluster.example.com:6443",
		AdapterGitHubApp:        "github.acme.com",
	}
	for adapter, baseHost := range cases {
		for _, h := range EgressHosts(adapter, baseHost) {
			if strings.ContainsAny(h, " \t:/") {
				t.Errorf("EgressHosts(%s, %q) returned %q: not a valid egress scope host segment", adapter, baseHost, h)
			}
		}
	}
}

// TestValidateBaseHost_KubernetesBearer locks that kubernetes rejects a bare
// IP literal base host (Blocker 1: no TLS SNI for an IP-literal destination,
// so the sandbox's egress interception can never authorize it) but accepts
// any DNS hostname, with or without a port.
func TestValidateBaseHost_KubernetesBearer(t *testing.T) {
	rejected := []string{
		"34.147.135.56",
		"34.147.135.56:6443",
		"https://34.147.135.56",
		"2001:db8::1",
		"[2001:db8::1]:6443",
	}
	for _, host := range rejected {
		if err := ValidateBaseHost(AdapterKubernetesBearer, host); !errors.Is(err, ErrBaseHostMustBeHostname) {
			t.Errorf("ValidateBaseHost(kubernetes, %q) = %v, want ErrBaseHostMustBeHostname", host, err)
		}
	}

	accepted := []string{
		"",
		"k8s.acme.internal",
		"k8s.acme.internal:6443",
		"gke-c4c0472d49e6471d92316a4b9be133063d35-27365390763.europe-west2-a.gke.goog",
	}
	for _, host := range accepted {
		if err := ValidateBaseHost(AdapterKubernetesBearer, host); err != nil {
			t.Errorf("ValidateBaseHost(kubernetes, %q) = %v, want nil", host, err)
		}
	}
}

// TestValidateBaseHost_APIKey locks that apikey rejects a bare IP literal base
// host but accepts a DNS hostname.
func TestValidateBaseHost_APIKey(t *testing.T) {
	for _, host := range []string{"10.0.0.1", "10.0.0.1:443", "[::1]"} {
		if err := ValidateBaseHost(AdapterAPIKey, host); !errors.Is(err, ErrBaseHostMustBeHostname) {
			t.Errorf("ValidateBaseHost(apikey, %q) = %v, want ErrBaseHostMustBeHostname", host, err)
		}
	}
	if err := ValidateBaseHost(AdapterAPIKey, "npm.pkg.github.com"); err != nil {
		t.Errorf("ValidateBaseHost(apikey, npm.pkg.github.com) = %v, want nil", err)
	}
}

// TestValidateBaseHost_NoRequirement locks that adapters with no hostname
// requirement (and unknown adapters) never reject an IP literal.
func TestValidateBaseHost_NoRequirement(t *testing.T) {
	for _, adapter := range []string{AdapterGitHubApp, "unknown_adapter"} {
		if err := ValidateBaseHost(adapter, "34.147.135.56"); err != nil {
			t.Errorf("ValidateBaseHost(%q, IP) = %v, want nil", adapter, err)
		}
	}
}

// TestEgressHosts_APIKey locks that an apikey connection serves exactly its
// declared host.
func TestEgressHosts_APIKey(t *testing.T) {
	want := []string{"npm.pkg.github.com"}
	if got := EgressHosts(AdapterAPIKey, "npm.pkg.github.com"); !slices.Equal(got, want) {
		t.Errorf("EgressHosts(apikey) = %v, want %v", got, want)
	}
	if got := EgressHosts(AdapterAPIKey, ""); got != nil {
		t.Errorf("EgressHosts(apikey, \"\") = %v, want nil", got)
	}
}
