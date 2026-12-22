package preflight

import (
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"strings"
	"testing"
	"time"
)

func TestVersionSupported(t *testing.T) {
	r := &Runner{Config: Config{SupportedIstioMinors: []string{"1.31", "1.30"}}}
	for version, want := range map[string]bool{"1.31.1": true, "1.30.4": true, "1.29.8": false, "1.32.0": false, "garbage": false} {
		if ok, _ := r.versionSupported(version); ok != want {
			t.Errorf("%s: supported=%v want %v", version, ok, want)
		}
	}
}

func TestClaimsAllManagedPods(t *testing.T) {
	selectsAll := map[string]any{"podSelector": map[string]any{"matchLabels": map[string]any{"spiffe.io/spire-managed-identity": "true"}}}
	if !claimsAllManagedPods(selectsAll) {
		t.Error("default registration should be flagged")
	}
	withFallback := map[string]any{"fallback": true, "podSelector": selectsAll["podSelector"]}
	if claimsAllManagedPods(withFallback) {
		t.Error("fallback registration is fine")
	}
	scoped := map[string]any{"namespaceSelector": map[string]any{}, "podSelector": selectsAll["podSelector"]}
	if claimsAllManagedPods(scoped) {
		t.Error("namespace-scoped registration is fine")
	}
}

// TestLoop_RetriesSoonAfterFailure pins the startup behaviour: a failed run is
// retried after RetryInterval (never longer than Interval), a passing run waits
// the full Interval.
func TestLoop_RetriesSoonAfterFailure(t *testing.T) {
	l := &Loop{Interval: 5 * time.Minute}
	if got := l.nextDelay(false); got != defaultRetryInterval {
		t.Fatalf("failure delay = %v, want %v", got, defaultRetryInterval)
	}
	if got := l.nextDelay(true); got != 5*time.Minute {
		t.Fatalf("success delay = %v, want interval", got)
	}
	short := &Loop{Interval: 5 * time.Second, RetryInterval: time.Minute}
	if got := short.nextDelay(false); got != 5*time.Second {
		t.Fatalf("retry must be capped at the interval, got %v", got)
	}
}

func TestClaimsAllManagedPods_MatchExpressions(t *testing.T) {
	spec := map[string]any{
		"podSelector": map[string]any{
			"matchExpressions": []any{map[string]any{"key": "spiffe.io/spire-managed-identity", "operator": "Exists"}},
		},
	}
	if !claimsAllManagedPods(spec) {
		t.Fatal("a matchExpressions catch-all must be detected")
	}
}

func TestResult_OKAndFailures(t *testing.T) {
	r := Result{Checks: []Check{{Name: "a", OK: true}, {Name: "b", OK: false, Message: "nope"}}}
	if r.OK() {
		t.Error("should fail")
	}
	if r.Failures() != "b: nope" {
		t.Errorf("failures = %q", r.Failures())
	}
	if (Result{}).OK() {
		t.Error("empty result must not pass")
	}
}

func TestPathNormalizationCheck(t *testing.T) {
	cases := map[string]struct {
		mesh string
		ok   bool
	}{
		"unset":                    {"trustDomain: x\n", true},
		"empty":                    {"", true},
		"BASE":                     {"pathNormalization:\n  normalization: BASE\n", true},
		"MERGE_SLASHES":            {"pathNormalization:\n  normalization: MERGE_SLASHES\n", true},
		"DECODE_AND_MERGE_SLASHES": {"pathNormalization:\n  normalization: DECODE_AND_MERGE_SLASHES\n", true},
		"NONE":                     {"pathNormalization:\n  normalization: NONE\n", false},
		"unknown":                  {"pathNormalization:\n  normalization: BOGUS\n", false},
		"invalid yaml":             {"pathNormalization: [", false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c := pathNormalizationCheck("istio-path-normalization", tc.mesh)
			if c.OK != tc.ok {
				t.Fatalf("ok=%v want %v (%s)", c.OK, tc.ok, c.Message)
			}
			if !tc.ok && c.Message == "" {
				t.Fatal("failure needs a message")
			}
		})
	}
}

func TestStandalonePreflight(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		desired, ready, updated int32
		generation              int64
		issuerGeneration        int64
		labels                  map[string]string
		wantFailure             string
	}{
		{"ready", 2, 2, 2, 1, 1, nil, ""},
		{"zero workers", 0, 0, 0, 1, 1, nil, "kora-cni"},
		{"partial coverage", 2, 1, 2, 1, 1, nil, "kora-cni"},
		{"partial update", 2, 2, 1, 1, 1, nil, "kora-cni"},
		{"stale generation", 2, 2, 2, 0, 1, nil, "kora-cni"},
		{"missing issuer", 2, 2, 2, 1, -1, nil, "workload-identity"},
		{"stale issuer", 2, 2, 2, 1, 0, nil, "workload-identity"},
		{"injection", 2, 2, 2, 1, 1, map[string]string{"istio-injection": "enabled"}, "capture-owner"},
		{"revision", 2, 2, 2, 1, 1, map[string]string{"istio.io/rev": "default"}, "capture-owner"},
		{"ambient", 2, 2, 2, 1, 1, map[string]string{"istio.io/dataplane-mode": "ambient"}, "capture-owner"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{Standalone: true, CaptureNamespace: "capture", SystemNamespace: "system"}
			c := fake.NewClientBuilder().WithObjects(
				&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: cfg.SystemNamespace, Labels: tc.labels}},
				&appsv1.DaemonSet{
					ObjectMeta: metav1.ObjectMeta{Name: "kora-cni", Namespace: cfg.CaptureNamespace, Generation: 1},
					Status:     appsv1.DaemonSetStatus{ObservedGeneration: tc.generation, DesiredNumberScheduled: tc.desired, NumberReady: tc.ready, UpdatedNumberScheduled: tc.updated},
				})
			if tc.issuerGeneration >= 0 {
				c.WithObjects(&appsv1.Deployment{
					ObjectMeta: metav1.ObjectMeta{Name: "kora-workload-identity", Namespace: cfg.SystemNamespace, Generation: 1},
					Status:     appsv1.DeploymentStatus{ObservedGeneration: tc.issuerGeneration, AvailableReplicas: 1},
				})
			}
			r := Runner{Config: cfg, Client: c.Build()}
			result := r.Run(t.Context())
			if result.OK() != (tc.wantFailure == "") || !strings.HasPrefix(result.Failures(), tc.wantFailure) {
				t.Fatalf("expected failure %q, got %q", tc.wantFailure, result.Failures())
			}
		})
	}
}
