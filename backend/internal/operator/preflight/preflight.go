// Package preflight verifies prerequisites for admitting tenant workloads.
package preflight

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spiffe/go-spiffe/v2/svid/x509svid"
	"github.com/spiffe/go-spiffe/v2/workloadapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	admissionv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// Config is the contract to verify against.
type Config struct {
	SPIRE            bool
	CaptureNamespace string
	TrustDomain      string
	SystemNamespace  string
	SPIREClassName   string
	SPIFFESocket     string
	WebhookNames     []string
}

// Check is one verified requirement.
type Check struct {
	Name    string
	OK      bool
	Message string
}

// Result is one complete preflight pass.
type Result struct {
	At     time.Time
	Checks []Check
}

// OK reports whether every check passed.
func (r Result) OK() bool {
	for _, c := range r.Checks {
		if !c.OK {
			return false
		}
	}
	return len(r.Checks) > 0
}

// Failures lists the failed checks as "name: message" lines.
func (r Result) Failures() string {
	var lines []string
	for _, c := range r.Checks {
		if !c.OK {
			lines = append(lines, c.Name+": "+c.Message)
		}
	}
	return strings.Join(lines, "; ")
}

// Runner executes the checks and remembers the latest result for the tenant
// reconciler to gate on.
type Runner struct {
	Client client.Reader
	Logger logging.Logger
	Config Config

	mu     sync.RWMutex
	latest *Result
}

// Latest returns the most recent result and whether one exists yet.
func (r *Runner) Latest() (Result, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.latest == nil {
		return Result{}, false
	}
	return *r.latest, true
}

// Run executes every check once and records the result.
func (r *Runner) Run(ctx context.Context) Result {
	res := Result{At: time.Now(), Checks: r.workloadChecks(ctx)}
	r.mu.Lock()
	r.latest = &res
	r.mu.Unlock()
	return res
}

// svidRegistrationGrace bounds how long a fresh pod waits for its SPIRE
// entry. The controller manager registers a pod a few seconds after it
// exists; until then the Workload API answers PermissionDenied.
const svidRegistrationGrace = 45 * time.Second

// spireWorkloadAPI verifies that this pod can fetch an SVID.
func (r *Runner) spireWorkloadAPI(ctx context.Context, fetch func(context.Context, ...workloadapi.ClientOption) ([]*x509svid.SVID, error)) Check {
	const name = "spire-workload-api"
	deadline := time.Now().Add(svidRegistrationGrace)
	var svids []*x509svid.SVID
	for {
		fetchCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		var err error
		svids, err = fetch(fetchCtx, workloadapi.WithAddr(r.Config.SPIFFESocket))
		cancel()
		if err == nil {
			break
		}
		if status.Code(err) != codes.PermissionDenied || time.Now().After(deadline) {
			return Check{Name: name, OK: false, Message: fmt.Sprintf("fetch SVID over %s: %v (is the SPIFFE CSI driver installed and is the operator registered)", r.Config.SPIFFESocket, err)}
		}
		select {
		case <-ctx.Done():
			return Check{Name: name, OK: false, Message: "fetch SVID: " + ctx.Err().Error()}
		case <-time.After(3 * time.Second):
		}
	}
	if len(svids) != 1 || svids[0].ID.TrustDomain().Name() != r.Config.TrustDomain || svids[0].ID.Path() != "/system/operator" {
		return Check{Name: name, Message: "expected one operator SVID in " + r.Config.TrustDomain}
	}
	return Check{Name: name, OK: true, Message: "SVID issued in " + r.Config.TrustDomain}
}

var clusterSPIFFEIDGVK = schema.GroupVersionKind{Group: "spire.spiffe.io", Version: "v1alpha1", Kind: "ClusterSPIFFEIDList"}

// SPIRERegistrations names the ClusterSPIFFEIDs that the chart installs.
func SPIRERegistrations() []string {
	return []string{"kora-system-component", "kora-tenant-agent", "kora-tenant-pool", "kora-tenant-service", "kora-tenant-sandbox"}
}

// clusterSPIFFEIDs checks only the registrations kora installs. Other workloads
// in the cluster may share this controller.
func (r *Runner) clusterSPIFFEIDs(ctx context.Context) Check {
	const name = "spire-controller-manager"
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(clusterSPIFFEIDGVK)
	if err := r.Client.List(ctx, list, client.MatchingLabels{"app.kubernetes.io/part-of": "kora"}); err != nil {
		if meta.IsNoMatchError(err) {
			return Check{Name: name, Message: "ClusterSPIFFEID CRD is not served; install spire-controller-manager"}
		}
		return Check{Name: name, Message: err.Error()}
	}
	var ns corev1.NamespaceList
	if err := r.Client.List(ctx, &ns, client.MatchingLabels{"runkora.io/role": "tenant"}); err != nil {
		return Check{Name: name, Message: err.Error()}
	}
	for _, expected := range SPIRERegistrations() {
		i := slices.IndexFunc(list.Items, func(item unstructured.Unstructured) bool { return item.GetName() == expected })
		if i < 0 {
			return Check{Name: name, Message: "missing SPIRE registration " + expected}
		}
		item := list.Items[i]
		className, _, _ := unstructured.NestedString(item.Object, "spec", "className")
		if className != r.Config.SPIREClassName {
			return Check{Name: name, Message: fmt.Sprintf("kora registration %s uses className %q but workloadIdentity.spire.className is %q", expected, className, r.Config.SPIREClassName)}
		}
		// SPIRE publishes stats once the registration selects a namespace.
		if len(ns.Items) == 0 && strings.HasPrefix(expected, "kora-tenant-") && item.Object["status"] == nil {
			continue
		}
		if failures := statFailures(item.Object); failures != "" {
			return Check{Name: name, Message: fmt.Sprintf("kora registration %s: %s; spire-controller-manager is not reconciling it", expected, failures)}
		}
	}
	return Check{Name: name, OK: true, Message: "registrations ready for class " + r.Config.SPIREClassName}
}

// statFailures reads status.stats.entryFailures and podEntryRenderFailures
// off a ClusterSPIFFEID; a nonzero count means the controller manager has
// the object but isn't successfully turning it into SPIRE registration
// entries. Missing status.stats fails too: the controller manager has not
// reconciled the object, and the check runs again on the next interval.
func statFailures(obj map[string]any) string {
	status, _ := obj["status"].(map[string]any)
	stats, _ := status["stats"].(map[string]any)
	if stats == nil {
		return "no status.stats yet"
	}
	entryFailures := statInt(stats["entryFailures"])
	podFailures := statInt(stats["podEntryRenderFailures"])
	if entryFailures == 0 && podFailures == 0 {
		return ""
	}
	return fmt.Sprintf("entryFailures=%d podEntryRenderFailures=%d", entryFailures, podFailures)
}

// statInt reads a numeric status field from unstructured JSON, which decodes
// whole numbers as either int64 or float64 depending on the client path.
func statInt(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case float64:
		return int64(n)
	default:
		return 0
	}
}

func (r *Runner) webhooks(ctx context.Context) Check {
	const name = "kora-webhooks"
	for _, hook := range r.Config.WebhookNames {
		var bundle []byte
		var policy *admissionv1.FailurePolicyType
		mw := &admissionv1.MutatingWebhookConfiguration{}
		if err := r.Client.Get(ctx, client.ObjectKey{Name: hook}, mw); err == nil && len(mw.Webhooks) > 0 {
			bundle, policy = mw.Webhooks[0].ClientConfig.CABundle, mw.Webhooks[0].FailurePolicy
		} else {
			vw := &admissionv1.ValidatingWebhookConfiguration{}
			if err := r.Client.Get(ctx, client.ObjectKey{Name: hook}, vw); err != nil || len(vw.Webhooks) == 0 {
				return Check{Name: name, OK: false, Message: fmt.Sprintf("webhook configuration %s not found", hook)}
			}
			bundle, policy = vw.Webhooks[0].ClientConfig.CABundle, vw.Webhooks[0].FailurePolicy
		}
		if len(bundle) == 0 {
			return Check{Name: name, OK: false, Message: fmt.Sprintf("%s has no caBundle yet", hook)}
		}
		if policy == nil || *policy != admissionv1.Fail {
			return Check{Name: name, OK: false, Message: fmt.Sprintf("%s failurePolicy is not Fail yet", hook)}
		}
	}
	return Check{Name: name, OK: true, Message: "both webhooks wired and fail closed"}
}

// Loop runs the checks on an interval until ctx ends. Every replica may run it;
// only the tenant reconciler (leader) acts on the result.
//
// A failed run is retried after RetryInterval rather than Interval. The
// startup run on a fresh pod races SPIRE entry propagation (the controller
// manager registers the pod a few seconds after it exists), and without the
// short retry every operator restart leaves tenants Degraded for a full
// Interval.
type Loop struct {
	Runner        *Runner
	Interval      time.Duration
	RetryInterval time.Duration
}

// defaultRetryInterval applies when RetryInterval is zero.
const defaultRetryInterval = 15 * time.Second

// nextDelay is how long to wait before the next run given the last result.
func (l *Loop) nextDelay(ok bool) time.Duration {
	if ok {
		return l.Interval
	}
	retry := l.RetryInterval
	if retry <= 0 {
		retry = defaultRetryInterval
	}
	return min(retry, l.Interval)
}

// NeedLeaderElection reports false so a follower promoted to leader has a
// fresh result to gate on.
func (l *Loop) NeedLeaderElection() bool { return false }

func (l *Loop) Start(ctx context.Context) error {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
		}
		res := l.Runner.Run(ctx)
		if res.OK() {
			l.Runner.Logger.Info(ctx, "preflight passed")
		} else {
			l.Runner.Logger.Error(ctx, "preflight failed", logging.Field{Key: "failures", Value: res.Failures()})
		}
		timer.Reset(l.nextDelay(res.OK()))
	}
}

func (r *Runner) workloadChecks(ctx context.Context) []Check {
	ds := &appsv1.DaemonSet{}
	err := r.Client.Get(ctx, client.ObjectKey{Namespace: r.Config.CaptureNamespace, Name: "kora-cni"}, ds)
	capture := Check{Name: "kora-cni", Message: "capture installer unavailable or incomplete"}
	if err != nil {
		capture.Message = err.Error()
	} else if ds.Status.DesiredNumberScheduled > 0 && ds.Status.NumberReady == ds.Status.DesiredNumberScheduled && ds.Status.UpdatedNumberScheduled == ds.Status.DesiredNumberScheduled && ds.Status.ObservedGeneration >= ds.Generation {
		capture.OK = true
		capture.Message = "capture installer ready"
	}
	ns := &corev1.Namespace{}
	mesh := Check{Name: "capture-owner", Message: "system namespace has conflicting mesh injection"}
	if err = r.Client.Get(ctx, client.ObjectKey{Name: r.Config.SystemNamespace}, ns); err != nil {
		mesh.Message = err.Error()
	} else if ns.Labels["istio-injection"] != "enabled" && ns.Labels["istio.io/rev"] == "" && ns.Labels["istio.io/dataplane-mode"] != "ambient" {
		mesh.OK = true
		mesh.Message = "workload capture"
	}
	if r.Config.SPIRE {
		return []Check{capture, mesh, r.spireWorkloadAPI(ctx, workloadapi.FetchX509SVIDs), r.clusterSPIFFEIDs(ctx), r.webhooks(ctx)}
	}
	issuer := Check{Name: "workload-identity", Message: "workload issuer unavailable"}
	deployment := &appsv1.Deployment{}
	if err = r.Client.Get(ctx, client.ObjectKey{Namespace: r.Config.SystemNamespace, Name: "kora-workload-identity"}, deployment); err != nil {
		issuer.Message = err.Error()
	} else if deployment.Status.AvailableReplicas > 0 && deployment.Status.ObservedGeneration >= deployment.Generation {
		issuer.OK = true
		issuer.Message = "workload issuer ready"
	}
	return []Check{capture, issuer, mesh, r.webhooks(ctx)}
}
