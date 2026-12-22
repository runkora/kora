// Package preflight verifies prerequisites for admitting tenant workloads.
package preflight

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	admissionv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// Config is the contract to verify against.
type Config struct {
	CaptureNamespace string
	SystemNamespace  string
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
