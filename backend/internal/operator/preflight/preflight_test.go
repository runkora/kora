package preflight

import (
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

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

func TestWorkloadPreflight(t *testing.T) {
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
			cfg := Config{CaptureNamespace: "capture", SystemNamespace: "system"}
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

func TestWorkloadSPIRERegistrations(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		tenant, missing, failed, ok bool
	}{
		{"before tenant creation", false, false, false, true},
		{"registration absent", false, true, false, false},
		{"tenant awaiting reconciliation", true, false, false, false},
		{"controller error", false, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := fake.NewClientBuilder()
			if tc.tenant {
				b.WithObjects(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "example", Labels: map[string]string{"runkora.io/role": "tenant"}}})
			}
			for _, name := range []string{"kora-system-component", "kora-tenant-agent", "kora-tenant-pool", "kora-tenant-service", "kora-tenant-sandbox"} {
				if tc.missing && name == "kora-tenant-agent" {
					continue
				}
				obj := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"className": "spire"}}}
				obj.SetGroupVersionKind(clusterSPIFFEIDGVK.GroupVersion().WithKind("ClusterSPIFFEID"))
				obj.SetName(name)
				obj.SetLabels(map[string]string{"app.kubernetes.io/part-of": "kora"})
				if name == "kora-system-component" {
					obj.Object["status"] = map[string]any{"stats": map[string]any{}}
				} else if tc.failed {
					obj.Object["status"] = map[string]any{"stats": map[string]any{"entryFailures": int64(1)}}
				}
				b.WithObjects(obj)
			}
			r := Runner{Client: b.Build(), Config: Config{SPIRE: true, SPIREClassName: "spire"}}
			if got := r.clusterSPIFFEIDs(t.Context()); got.OK != tc.ok {
				t.Fatalf("check = %+v", got)
			}
		})
	}
}
