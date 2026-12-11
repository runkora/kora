package agents

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/trace"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"

	sandboxfolder "github.com/runkora/kora/backend/internal/agents/sandbox/folder"
	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/declarative/v1alpha1"
	"github.com/runkora/kora/backend/internal/platform/limits"
	"github.com/runkora/kora/backend/internal/platform/logging"
	si "github.com/runkora/kora/backend/internal/platform/sandboximages/v1alpha1"
)

// ── The pod count under the sandbox lock ─────────────────────────────────────

const limitNamespace = "kora-tenant-t-1"

// limitPod is a sandbox pod of the tenant in the given phase.
func limitPod(name string, phase corev1.PodPhase) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: limitNamespace,
			Labels: map[string]string{sandboxfolder.RoleLabel: sandboxfolder.RoleSandbox},
		},
		Status: corev1.PodStatus{Phase: phase},
	}
}

func terminatingPod(name string) *corev1.Pod {
	p := limitPod(name, corev1.PodRunning)
	now := metav1.Now()
	p.DeletionTimestamp = &now
	p.Finalizers = []string{"kubernetes"}
	return p
}

// guardProbe stands in for the tenant lock: it counts the holds and tells whether fn ran inside one.
type guardProbe struct {
	holds  int
	inside bool
}

func (g *guardProbe) limit(maxSandboxes int64) *SandboxLimit {
	return &SandboxLimit{Max: maxSandboxes, Guard: func(ctx context.Context, fn func(ctx context.Context) error) error {
		g.holds++
		g.inside = true
		defer func() { g.inside = false }()
		return fn(ctx)
	}}
}

// provisionerWith serves the pods from a fake API server.
func provisionerWith(pods ...*corev1.Pod) (*K8sProvisioner, *fake.Clientset) {
	objs := make([]runtime.Object, 0, len(pods))
	for _, p := range pods {
		objs = append(objs, p)
	}
	client := fake.NewClientset(objs...)
	return &K8sProvisioner{client: client, logger: logging.NewLoggerWithOutput(io.Discard)}, client
}

func createUnderLimit(t *testing.T, p *K8sProvisioner, limit *SandboxLimit) (bool, int64, error) {
	t.Helper()
	created, _, before, err := createGrowing(t, p, limit)
	return created, before, err
}

// createGrowing is createUnderLimit that also reports whether the tenant holds one more sandbox.
func createGrowing(t *testing.T, p *K8sProvisioner, limit *SandboxLimit) (created, grew bool, before int64, err error) {
	t.Helper()
	pod := limitPod("sandbox-run-1", corev1.PodPending)
	pod.Namespace = limitNamespace
	return p.createSandboxPod(t.Context(), trace.SpanFromContext(t.Context()), "run-1", pod, limitNamespace, limit)
}

// A replace of the run's own pod swaps one sandbox for another, so it records no threshold crossing,
// and a first sandbox does.
func TestSandboxLimit_ReplaceDoesNotGrowTheTenant(t *testing.T) {
	replacing := (&guardProbe{}).limit(3)
	replacing.ReplaceExisting = true
	p, _ := provisionerWith(limitPod("sandbox-run-1", corev1.PodRunning), limitPod("sandbox-a", corev1.PodRunning))
	created, grew, _, err := createGrowing(t, p, replacing)
	if err != nil || !created || grew {
		t.Fatalf("replace: created %v grew %v err %v, want a create that does not grow the tenant", created, grew, err)
	}

	p, _ = provisionerWith(limitPod("sandbox-a", corev1.PodRunning))
	created, grew, _, err = createGrowing(t, p, (&guardProbe{}).limit(3))
	if err != nil || !created || !grew {
		t.Fatalf("first sandbox: created %v grew %v err %v, want a create that grows the tenant", created, grew, err)
	}
}

// A lock transaction that fails to commit after the create leaves the pod in place. The call still
// reports the growth, so the caller records the crossing for a pod a retry will reuse.
func TestSandboxLimit_CommitFailureAfterCreateStillReportsGrowth(t *testing.T) {
	errCommit := errors.New("commit failed")
	limit := &SandboxLimit{Max: 3, Guard: func(ctx context.Context, fn func(ctx context.Context) error) error {
		if err := fn(ctx); err != nil {
			return err
		}
		return errCommit
	}}
	p, client := provisionerWith(limitPod("sandbox-a", corev1.PodRunning))
	_, grew, before, err := createGrowing(t, p, limit)
	if !errors.Is(err, errCommit) || !grew || before != 1 {
		t.Fatalf("grew %v before %d err %v, want growth over one other sandbox and the commit error", grew, before, err)
	}
	if !podExists(t, client, "sandbox-run-1") {
		t.Fatal("the pod was created before the commit failed, so it must exist")
	}
}

// The same holds for the second lock hold after a dead pod is replaced: a commit that fails after the
// create still reports the growth, so the caller records the crossing and the retry reuses the pod.
func TestSandboxLimit_SecondHoldCommitFailureStillReportsGrowth(t *testing.T) {
	errCommit := errors.New("commit failed")
	holds := 0
	limit := &SandboxLimit{Max: 3, Guard: func(ctx context.Context, fn func(ctx context.Context) error) error {
		holds++
		if err := fn(ctx); err != nil {
			return err
		}
		if holds == 2 {
			return errCommit
		}
		return nil
	}}
	p, client := provisionerWith(limitPod("sandbox-run-1", corev1.PodFailed), limitPod("sandbox-a", corev1.PodRunning))
	created, grew, before, err := createGrowing(t, p, limit)
	if !errors.Is(err, errCommit) || !created || !grew || before != 1 {
		t.Fatalf("created %v grew %v before %d err %v, want the create, growth over one other sandbox and the commit error", created, grew, before, err)
	}
	if !podExists(t, client, "sandbox-run-1") {
		t.Fatal("the pod was created before the commit failed, so it must exist")
	}
}

func podExists(t *testing.T, c *fake.Clientset, name string) bool {
	t.Helper()
	_, err := c.CoreV1().Pods(limitNamespace).Get(t.Context(), name, metav1.GetOptions{})
	return err == nil
}

func TestSandboxLimit_BelowTheLimitCreatesUnderTheLock(t *testing.T) {
	p, client := provisionerWith(limitPod("sandbox-a", corev1.PodRunning))
	probe := &guardProbe{}
	var insideAtCreate bool
	client.PrependReactor("create", "pods", func(clienttesting.Action) (bool, runtime.Object, error) {
		insideAtCreate = probe.inside
		return false, nil, nil
	})

	created, before, err := createUnderLimit(t, p, probe.limit(2))
	if err != nil || !created || before != 1 {
		t.Fatalf("created %v before %d err %v, want a create after one other sandbox", created, before, err)
	}
	if !insideAtCreate {
		t.Error("the pod was created outside the tenant lock")
	}
	if probe.inside {
		t.Error("the lock is still held after the create: the wait for Ready would run under it")
	}
}

// TestSandboxLimit_CountsLivePods holds what counts against the limit and what is exempt from it. An
// "own pod" row has a live pod of the run's name, the retry of a run that already holds a place.
func TestSandboxLimit_CountsLivePods(t *testing.T) {
	headroom := limitPod("headroom", corev1.PodRunning)
	headroom.Labels = map[string]string{"runkora.io/role": "headroom"}
	for _, tc := range []struct {
		name        string
		pods        []*corev1.Pod
		max         int64
		unset       bool
		wantCreated bool
		wantBefore  int64
		refused     bool
		wantCurrent int64 // the live count the refusal reports
	}{
		{name: "at the limit refuses", pods: []*corev1.Pod{limitPod("sandbox-a", corev1.PodRunning), limitPod("sandbox-b", corev1.PodPending)}, max: 2, refused: true, wantCurrent: 2},
		{name: "another run's retry is not exempt", pods: []*corev1.Pod{limitPod("sandbox-a", corev1.PodRunning), limitPod("sandbox-b", corev1.PodRunning)}, max: 2, refused: true, wantCurrent: 2},
		{name: "a limit of zero refuses every sandbox", max: 0, refused: true},
		{
			name: "pods that hold nothing do not count", max: 2, wantCreated: true, wantBefore: 1,
			pods: []*corev1.Pod{
				limitPod("done", corev1.PodSucceeded), limitPod("failed", corev1.PodFailed),
				terminatingPod("going"), headroom, limitPod("live", corev1.PodRunning),
			},
		},
		{name: "the run's own live pod is reused", pods: []*corev1.Pod{limitPod("sandbox-run-1", corev1.PodRunning), limitPod("sandbox-a", corev1.PodRunning)}, max: 2, wantBefore: 1},
		{name: "a terminating pod of the run's name is replaced at the limit", pods: []*corev1.Pod{terminatingPod("sandbox-run-1"), limitPod("sandbox-a", corev1.PodRunning)}, max: 2, wantCreated: true, wantBefore: 1},
		{name: "a failed pod of the run's name is replaced at the limit", pods: []*corev1.Pod{limitPod("sandbox-run-1", corev1.PodFailed), limitPod("sandbox-a", corev1.PodRunning)}, max: 2, wantCreated: true, wantBefore: 1},
		{name: "no limit takes no lock", pods: []*corev1.Pod{limitPod("sandbox-a", corev1.PodRunning), limitPod("sandbox-b", corev1.PodRunning)}, unset: true, wantCreated: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, client := provisionerWith(tc.pods...)
			probe := &guardProbe{}
			var limit *SandboxLimit
			if !tc.unset {
				limit = probe.limit(tc.max)
			}
			created, before, err := createUnderLimit(t, p, limit)

			if tc.refused {
				exceeded, ok := errors.AsType[*limits.ExceededError](err)
				if !ok || exceeded.Limit != limits.ConcurrentSandboxes || exceeded.Max != tc.max || exceeded.Current != tc.wantCurrent {
					t.Fatalf("err = %v, want concurrent_sandboxes %d of %d", err, tc.wantCurrent, tc.max)
				}
				if created || podExists(t, client, "sandbox-run-1") {
					t.Error("a refused provision created the pod")
				}
				if probe.holds != 1 {
					t.Errorf("lock holds = %d, want 1", probe.holds)
				}
				return
			}
			if err != nil || created != tc.wantCreated || before != tc.wantBefore {
				t.Fatalf("created %v before %d err %v, want created %v before %d", created, before, err, tc.wantCreated, tc.wantBefore)
			}
			if tc.unset && (probe.holds != 0 || !podExists(t, client, "sandbox-run-1")) {
				t.Errorf("an unset limit held the lock %d times or did not create the pod", probe.holds)
			}
		})
	}
}

// The wait for a dead pod to go away happens between two holds of the lock, never inside one.
func TestSandboxLimit_DeadPodWaitRunsOutsideTheLock(t *testing.T) {
	p, client := provisionerWith(limitPod("sandbox-run-1", corev1.PodFailed), limitPod("sandbox-a", corev1.PodRunning))
	probe := &guardProbe{}
	var insideAtGet []bool
	client.PrependReactor("get", "pods", func(a clienttesting.Action) (bool, runtime.Object, error) {
		if a.(clienttesting.GetAction).GetName() == "sandbox-run-1" {
			insideAtGet = append(insideAtGet, probe.inside)
		}
		return false, nil, nil
	})

	created, grew, _, err := createGrowing(t, p, probe.limit(2))
	if err != nil || !created {
		t.Fatalf("created %v err %v, want the dead pod replaced", created, err)
	}
	if !grew {
		t.Error("replacing a dead pod reported no growth, want the tenant's live count to have risen")
	}
	if probe.holds != 2 {
		t.Errorf("lock holds = %d, want 2: one to remove the dead pod, one to create", probe.holds)
	}
	// The first get reads the dead pod under the lock. Every get after the delete polls outside it.
	if len(insideAtGet) < 2 || !insideAtGet[0] {
		t.Fatalf("gets of the sandbox pod inside the lock = %v, want the first inside", insideAtGet)
	}
	for _, in := range insideAtGet[1:] {
		if in {
			t.Errorf("the wait for the pod to go polled under the tenant lock: %v", insideAtGet)
		}
	}
}

// A replace that the limit refuses leaves the run its sandbox, and one it admits swaps the pods.
func TestSandboxLimit_ReplaceExistingKeepsTheOldPodOnRefusal(t *testing.T) {
	limitOf := func(maxSandboxes int64) *SandboxLimit {
		l := (&guardProbe{}).limit(maxSandboxes)
		l.ReplaceExisting = true
		return l
	}
	// The tenant's other sandboxes already fill the limit, so the successor is refused.
	p, client := provisionerWith(limitPod("sandbox-run-1", corev1.PodRunning), limitPod("sandbox-a", corev1.PodRunning), limitPod("sandbox-b", corev1.PodRunning))
	created, _, err := createUnderLimit(t, p, limitOf(2))
	if !errors.Is(err, limits.ErrLimitExceeded) || created {
		t.Fatalf("created %v err %v, want a refusal", created, err)
	}
	if !podExists(t, client, "sandbox-run-1") {
		t.Fatal("a refused replace deleted the run's sandbox")
	}

	p, client = provisionerWith(limitPod("sandbox-run-1", corev1.PodRunning), limitPod("sandbox-a", corev1.PodRunning))
	deleted := false
	client.PrependReactor("delete", "pods", func(clienttesting.Action) (bool, runtime.Object, error) {
		deleted = true
		return false, nil, nil
	})
	created, _, err = createUnderLimit(t, p, limitOf(2))
	if err != nil || !created || !deleted {
		t.Fatalf("created %v deleted %v err %v, want the old pod replaced", created, deleted, err)
	}
}

// A replace of a live pod holds the lock until the old pod is gone and the successor exists, so
// another run cannot take the freed slot while the old pod terminates.
func TestSandboxLimit_ReplaceHoldsTheSlotWhileTheOldPodTerminates(t *testing.T) {
	p, client := provisionerWith(limitPod("sandbox-run-1", corev1.PodRunning), limitPod("sandbox-a", corev1.PodRunning))
	probe := &guardProbe{}
	limit := probe.limit(2)
	limit.ReplaceExisting = true

	gvr := corev1.SchemeGroupVersion.WithResource("pods")
	client.PrependReactor("delete", "pods", func(a clienttesting.Action) (bool, runtime.Object, error) {
		// The foreground delete is slow: the pod stays visible, terminating, until the second poll.
		return true, nil, nil
	})
	var insideAtGet []bool
	client.PrependReactor("get", "pods", func(a clienttesting.Action) (bool, runtime.Object, error) {
		if a.(clienttesting.GetAction).GetName() != "sandbox-run-1" {
			return false, nil, nil
		}
		insideAtGet = append(insideAtGet, probe.inside)
		if len(insideAtGet) == 1 {
			return true, terminatingPod("sandbox-run-1"), nil
		}
		_ = client.Tracker().Delete(gvr, limitNamespace, "sandbox-run-1")
		return false, nil, nil
	})
	var insideAtCreate bool
	client.PrependReactor("create", "pods", func(clienttesting.Action) (bool, runtime.Object, error) {
		insideAtCreate = probe.inside
		return false, nil, nil
	})

	created, _, err := createUnderLimit(t, p, limit)
	if err != nil || !created {
		t.Fatalf("created %v err %v, want the replacement created", created, err)
	}
	if probe.holds != 1 {
		t.Errorf("lock holds = %d, want 1: the slot is held from the delete to the create", probe.holds)
	}
	if len(insideAtGet) < 2 {
		t.Fatalf("gets of the old pod = %v, want a wait for it to go", insideAtGet)
	}
	for _, in := range insideAtGet {
		if !in {
			t.Errorf("the wait for the old pod to go ran outside the tenant lock: %v", insideAtGet)
		}
	}
	if !insideAtCreate {
		t.Error("the successor was created outside the tenant lock")
	}
}

// ── RunService: the limit, the events and the size recheck ───────────────────

// fakeSandboxLimiter records what the run service asks of the store.
type fakeSandboxLimiter struct {
	fakeRefusals
	mu       sync.Mutex
	locked   []string
	crossed  [][2]int64
	crossErr error
}

func (f *fakeSandboxLimiter) WithSandboxLock(ctx context.Context, tenantID string, fn func(ctx context.Context) error) error {
	f.mu.Lock()
	f.locked = append(f.locked, tenantID)
	f.mu.Unlock()
	return fn(ctx)
}

func (f *fakeSandboxLimiter) RecordSandboxCrossed(_ context.Context, _ string, before, max int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.crossed = append(f.crossed, [2]int64{before, max})
	return f.crossErr
}

func sandboxLimits(l declarative.Limits) fakeLimits { return fakeLimits{"t-1": l} }

func limitedRunService(t *testing.T, l declarative.Limits) (*testServiceFacade, *mockRepository, *mockK8s, *fakeSandboxLimiter) {
	t.Helper()
	svc, repo, k8s, _ := newTestService(t)
	seedEnvironments(t, repo, k8s)
	store := &fakeSandboxLimiter{}
	svc.run.SetTenantLimits(sandboxLimits(l), store)
	return svc, repo, k8s, store
}

func TestRunServiceSandboxLimit_PassedToTheProvisioner(t *testing.T) {
	svc, _, k8s, store := limitedRunService(t, declarative.Limits{ConcurrentSandboxes: new(int32(3))})

	if _, err := svc.run.ProvisionSandbox(t.Context(), "run-1", "", false); err != nil {
		t.Fatal(err)
	}
	if k8s.provisionSpec.Limit == nil || k8s.provisionSpec.Limit.Max != 3 {
		t.Fatalf("limit = %+v, want a max of 3", k8s.provisionSpec.Limit)
	}
	if err := k8s.provisionSpec.Limit.Guard(t.Context(), func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(store.locked) != 1 || store.locked[0] != "t-1" {
		t.Errorf("locked = %v, want the run's tenant", store.locked)
	}
	// The mock creates the pod, so the thresholds are recorded from the count it reports.
	if len(store.crossed) != 1 || store.crossed[0][1] != 3 {
		t.Errorf("crossed = %v, want one record against the max of 3", store.crossed)
	}
}

func TestRunServiceSandboxLimit_UnsetChangesNothing(t *testing.T) {
	svc, _, k8s, store := limitedRunService(t, declarative.Limits{Agents: new(int32(1))})

	if _, err := svc.run.ProvisionSandbox(t.Context(), "run-1", "", false); err != nil {
		t.Fatal(err)
	}
	if k8s.provisionSpec.Limit != nil || len(store.crossed) != 0 || len(store.seen) != 0 {
		t.Errorf("limit %+v crossed %v refused %v, want none", k8s.provisionSpec.Limit, store.crossed, store.seen)
	}
}

func TestRunServiceSandboxLimit_ReusedPodRecordsNoThreshold(t *testing.T) {
	svc, _, k8s, store := limitedRunService(t, declarative.Limits{ConcurrentSandboxes: new(int32(3))})
	k8s.provisionReused = true

	if _, err := svc.run.ProvisionSandbox(t.Context(), "run-1", "", false); err != nil {
		t.Fatal(err)
	}
	if len(store.crossed) != 0 {
		t.Errorf("crossed = %v, want none: no pod was created", store.crossed)
	}
}

func TestRunServiceSandboxLimit_RefusalRecordsEventAndIs403(t *testing.T) {
	svc, _, k8s, store := limitedRunService(t, declarative.Limits{ConcurrentSandboxes: new(int32(3))})
	k8s.provisionSandboxErr = &limits.ExceededError{Limit: limits.ConcurrentSandboxes, Max: 3, Current: 3}
	c := NewController(svc.at, svc.run, nil, nil, nil, nil, nil, &allowAllEvaluator{}, nil, "", logging.NewLoggerWithOutput(io.Discard))

	w := httptest.NewRecorder()
	c.handleProvisionSandbox(w, callbackReq(http.MethodPost, "/internal/runs/run-1/provision-sandbox", `{}`))

	var body api.APIError
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusForbidden || body.Code != "LIMIT_EXCEEDED" || !strings.Contains(body.Message, "3 concurrent sandboxes") {
		t.Errorf("status %d body %s, want 403 LIMIT_EXCEEDED naming the limit, never 503", w.Code, w.Body.String())
	}
	if len(store.seen) != 1 || store.seen[0].Limit != limits.ConcurrentSandboxes {
		t.Errorf("refusals = %v, want one concurrent_sandboxes event", store.seen)
	}
	if len(store.crossed) != 0 {
		t.Errorf("crossed = %v, want none on a refusal", store.crossed)
	}
}

// A size cap below an environment saved earlier refuses at provision, before any pod.
func TestRunServiceSandboxSize_RecheckAtProvision(t *testing.T) {
	// env-go is 4 CPU, 8Gi memory, 20Gi disk.
	for _, tc := range []struct {
		name      string
		cap       declarative.SandboxSizeCap
		dimension string
	}{
		{"cpu", declarative.SandboxSizeCap{CPU: "2"}, "cpu"},
		{"memory", declarative.SandboxSizeCap{Memory: "4Gi"}, "memory"},
		{"disk", declarative.SandboxSizeCap{Disk: "10Gi"}, "disk"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, k8s, _ := limitedRunService(t, declarative.Limits{SandboxSize: &tc.cap})
			_, err := svc.run.ProvisionSandbox(t.Context(), "run-1", "go", false)
			exceeded, ok := errors.AsType[*limits.ExceededError](err)
			if !ok || exceeded.Limit != limits.SandboxSize || exceeded.Dimension != tc.dimension {
				t.Fatalf("err = %v, want a sandbox_size refusal on %s", err, tc.dimension)
			}
			if k8s.provisionSandboxCalls != 0 {
				t.Error("a sandbox above the cap still created a pod")
			}
		})
	}

	svc, _, _, _ := limitedRunService(t, declarative.Limits{SandboxSize: &declarative.SandboxSizeCap{Memory: "8Gi", CPU: "4", Disk: "20Gi"}})
	if _, err := svc.run.ProvisionSandbox(t.Context(), "run-1", "go", false); err != nil {
		t.Errorf("a sandbox at the cap: %v", err)
	}
}

// The built-in default environment of an agent with none attached takes the install's default size lowered to
// the tenant's cap, so a cap below that default does not refuse every sandbox of such an agent. A tenant with no
// cap keeps the install's size.
func TestRunServiceBuiltInEnvironment_ClampedToTheCap(t *testing.T) {
	at := AgentType{TenantID: "t-1"}
	install := testSizes.Default

	svc, _, _, _ := limitedRunService(t, declarative.Limits{SandboxSize: &declarative.SandboxSizeCap{Memory: "1Gi"}})
	envs, err := svc.run.agentEnvironments(t.Context(), at)
	if err != nil || len(envs) != 1 {
		t.Fatalf("environments = %v, %v", envs, err)
	}
	if envs[0].Size.Memory != "1Gi" || envs[0].Size.CPU != install.CPU || envs[0].Size.Disk != install.Disk {
		t.Errorf("size = %+v, want the install default with memory 1Gi", envs[0].Size)
	}
	if err := svc.run.sandboxSizeRefusal("t-1", envs[0].Size); err != nil {
		t.Errorf("the built-in environment is refused under the cap: %v", err)
	}

	for name, l := range map[string]declarative.Limits{
		"no limits":            {},
		"limits without a cap": {Agents: new(int32(5))},
	} {
		t.Run(name, func(t *testing.T) {
			svc, _, _, _ := limitedRunService(t, l)
			envs, err := svc.run.agentEnvironments(t.Context(), at)
			if err != nil || envs[0].Size != install {
				t.Errorf("size = %+v, %v, want the install default %+v", envs[0].Size, err, install)
			}
		})
	}
}

// Provisions of one tenant queue in the process, one at a time, before the database lock, so waiters hold no
// pool connection. Another tenant is not held, and a waiter leaves when its context ends.
func TestRunServiceSandboxLimit_QueuesProvisionsInProcess(t *testing.T) {
	svc, _, _, store := limitedRunService(t, declarative.Limits{ConcurrentSandboxes: new(int32(3))})
	svc.run.tenantLimits = fakeLimits{"t-1": {ConcurrentSandboxes: new(int32(3))}, "t-2": {ConcurrentSandboxes: new(int32(3))}}
	first, second := svc.run.sandboxLimit("t-1"), svc.run.sandboxLimit("t-1")
	other := svc.run.sandboxLimit("t-2")

	inside, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- first.Guard(t.Context(), func(context.Context) error {
			close(inside)
			<-release
			return nil
		})
	}()
	<-inside

	// A second provision of the tenant waits without reaching the database lock, and leaves with its context.
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	err := second.Guard(ctx, func(context.Context) error { t.Error("a queued provision ran"); return nil })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("queued provision = %v, want the context's deadline", err)
	}
	store.mu.Lock()
	reached := len(store.locked)
	store.mu.Unlock()
	if reached != 1 {
		t.Errorf("the database lock was taken %d times while one provision held the slot, want 1", reached)
	}

	// Another tenant is not held back.
	if err := other.Guard(t.Context(), func(context.Context) error { return nil }); err != nil {
		t.Errorf("provision of another tenant: %v", err)
	}

	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := second.Guard(t.Context(), func(context.Context) error { return nil }); err != nil {
		t.Errorf("provision after the slot freed: %v", err)
	}
}

// ── Environment writes ───────────────────────────────────────────────────────

func limitedEnvironmentService(cap declarative.SandboxSizeCap) *EnvironmentService {
	svc := newEnvironmentService(&fakeEnvStore{envs: map[string]Environment{}}, &mockK8s{sandboxImages: map[string]*si.SandboxImage{
		"kora-base": validSandboxImage("kora-base", "ghcr.io/runkora/base:1", "sha256:b"),
	}})
	svc.SetTenantLimits(sandboxLimits(declarative.Limits{SandboxSize: &cap}))
	return svc
}

func TestEnvironmentSizeCap_EachDimension(t *testing.T) {
	ctx := withTenantCtx(t.Context(), "t-1")
	capped := declarative.SandboxSizeCap{CPU: "2", Memory: "4Gi", Disk: "10Gi"}
	for _, tc := range []struct {
		name      string
		size      EnvironmentSize
		dimension string
	}{
		{"cpu", EnvironmentSize{CPU: "3"}, "cpu"},
		{"memory", EnvironmentSize{Memory: "5Gi"}, "memory"},
		{"disk", EnvironmentSize{Disk: "11Gi"}, "disk"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := limitedEnvironmentService(capped).CreateEnvironment(ctx, EnvironmentRequest{Name: "big", Size: tc.size})
			exceeded, ok := errors.AsType[*limits.ExceededError](err)
			if !ok || exceeded.Limit != limits.SandboxSize || exceeded.Dimension != tc.dimension {
				t.Fatalf("err = %v, want a sandbox_size refusal on %s", err, tc.dimension)
			}
			if !strings.Contains(exceeded.Error(), tc.dimension) {
				t.Errorf("message %q does not name the dimension", exceeded.Error())
			}
		})
	}

	// At the cap, and below it, an environment is written; an unset dimension keeps the install maximum.
	for _, size := range []EnvironmentSize{{CPU: "2", Memory: "4Gi", Disk: "10Gi"}, {CPU: "1"}} {
		if _, err := limitedEnvironmentService(capped).CreateEnvironment(ctx, EnvironmentRequest{Name: "ok", Size: size}); err != nil {
			t.Errorf("size %+v: %v", size, err)
		}
	}
	if _, err := limitedEnvironmentService(declarative.SandboxSizeCap{CPU: "2"}).CreateEnvironment(ctx, EnvironmentRequest{Name: "mem", Size: EnvironmentSize{Memory: "12Gi"}}); err != nil {
		t.Errorf("a dimension without a cap: %v", err)
	}
}

// A size the request omits comes from the tenant's default, clamped to its cap, so a cap below the install
// default does not refuse a request that wrote no size.
func TestEnvironmentSizeCap_OmittedSizeFollowsTheClampedDefault(t *testing.T) {
	ctx := withTenantCtx(t.Context(), "t-1")
	env, err := limitedEnvironmentService(declarative.SandboxSizeCap{CPU: "1", Memory: "2Gi"}).CreateEnvironment(ctx, EnvironmentRequest{Name: "plain"})
	if err != nil {
		t.Fatalf("omitted size under a cap below the install default: %v", err)
	}
	if env.Size.CPU != "1" || env.Size.Memory != "2Gi" || env.Size.Disk != testSizes.Default.Disk {
		t.Errorf("size = %+v, want the default clamped to the cap", env.Size)
	}
}

// A cap above the install maximum leaves the install maximum as the refusal.
func TestEnvironmentSizeCap_InstallMaximumStillApplies(t *testing.T) {
	ctx := withTenantCtx(t.Context(), "t-1")
	_, err := limitedEnvironmentService(declarative.SandboxSizeCap{Memory: "128Gi"}).CreateEnvironment(ctx, EnvironmentRequest{Name: "huge", Size: EnvironmentSize{Memory: "64Gi"}})
	if !errors.Is(err, ErrInvalidEnvironment) || errors.Is(err, limits.ErrLimitExceeded) {
		t.Fatalf("err = %v, want the install maximum's invalid environment", err)
	}
}

func TestEnvironmentSizeCap_UpdateRefuses(t *testing.T) {
	ctx := withTenantCtx(t.Context(), "t-1")
	svc := limitedEnvironmentService(declarative.SandboxSizeCap{Memory: "4Gi"})
	svc.repo.(*fakeEnvStore).envs["e1"] = Environment{ID: "e1", TenantID: "t-1", Slug: "go", Name: "Go", SandboxImage: "kora-base", Size: testSizes.Default}
	_, err := svc.UpdateEnvironment(ctx, EnvironmentRequest{ID: "e1", Slug: "go", Name: "Go", Size: EnvironmentSize{Memory: "8Gi"}})
	if !errors.Is(err, limits.ErrLimitExceeded) {
		t.Fatalf("err = %v, want a size refusal", err)
	}
}

func TestHandleEnvironment_SizeCapIs403(t *testing.T) {
	svc := limitedEnvironmentService(declarative.SandboxSizeCap{Memory: "4Gi"})
	c := NewController(nil, nil, svc, nil, nil, nil, nil, &allowAllEvaluator{}, nil, "", logging.NewLoggerWithOutput(io.Discard))
	req := withTenantRequest(httptest.NewRequest(http.MethodPost, "/api/v1/environments", strings.NewReader(`{"name":"big","size":{"memory":"8Gi"}}`)), "t-1")
	w := httptest.NewRecorder()
	c.handleCreateEnvironment(w, req)

	var body struct {
		Code, Message string
		Details       map[string]any
	}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if w.Code != http.StatusForbidden || body.Code != "LIMIT_EXCEEDED" || body.Details["limit"] != "sandbox_size" || body.Details["dimension"] != "memory" {
		t.Errorf("status %d body %s, want 403 LIMIT_EXCEEDED naming sandbox_size and memory", w.Code, w.Body.String())
	}
}

func TestEnvironmentApplier_SizeCapIsInvalid(t *testing.T) {
	k8s := &mockK8s{sandboxImages: map[string]*si.SandboxImage{"kora-go": validSandboxImage("kora-go", "ghcr.io/acme/go:1", "sha256:go")}}
	store := &fakeEnvStore{envs: map[string]Environment{}}
	svc := NewEnvironmentService(store, newMockRepository(), k8s, k8s, fakeWriteChecker{}, lockedTenants{applierTenant: true}, EnvironmentServiceConfig{
		TenantNamespaceFn: func(id string) string { return "kora-tenant-" + id },
		EnvironmentSizes:  testSizes,
	}, logging.NewLoggerWithOutput(io.Discard))
	svc.SetTenantLimits(fakeLimits{applierTenant: {SandboxSize: &declarative.SandboxSizeCap{Memory: "4Gi"}}})
	a := NewEnvironmentApplier(store, svc)

	spec := v1alpha1.EnvironmentSpec{DisplayName: "Go", SandboxImage: "kora-go", Size: v1alpha1.EnvironmentSize{Memory: "8Gi"}}
	res, err := a.Apply(t.Context(), item(t, "go", "uid-1", 1, spec, nil))
	if err != nil || res.Outcome != declarative.OutcomeInvalid || !strings.Contains(res.Message, "memory") {
		t.Fatalf("apply = %+v, %v, want invalid with the dimension in the message", res, err)
	}
	if store.writes != 0 {
		t.Error("a refused environment was written")
	}
}

// A pod that never turns Ready was still created, so its crossing is recorded.
func TestRunServiceSandboxLimit_CreatedPodRecordsThresholdWhenStartFails(t *testing.T) {
	svc, _, k8s, store := limitedRunService(t, declarative.Limits{ConcurrentSandboxes: new(int32(3))})
	k8s.provisionSandboxErr, k8s.provisionCreatedThenFailed = errors.New("wait for sandbox pod ready: timeout"), true

	if _, err := svc.run.ProvisionSandbox(t.Context(), "run-1", "", false); err == nil {
		t.Fatal("provision succeeded, want the start failure")
	}
	if len(store.crossed) != 1 {
		t.Errorf("crossed = %v, want the crossing of the created pod", store.crossed)
	}
}

// An environment replacement the limit refuses leaves the run's recorded environment as it was, so an
// unnamed provision after the old pod dies does not start the rejected one.
func TestRunServiceSandboxLimit_RefusedReplacementKeepsRecordedEnvironment(t *testing.T) {
	svc, repo, k8s, _ := limitedRunService(t, declarative.Limits{ConcurrentSandboxes: new(int32(3))})
	goID := "env-go"
	repo.runs["run-1"].EnvironmentID = &goID
	k8s.podEnv, k8s.podLive = "env-go", true
	k8s.provisionSandboxErr = &limits.ExceededError{Limit: limits.ConcurrentSandboxes, Max: 3, Current: 3}

	if _, err := svc.run.ProvisionSandbox(t.Context(), "run-1", "node", true); err == nil {
		t.Fatal("replacement succeeded, want the refusal")
	}
	if got := repo.runs["run-1"].EnvironmentID; got == nil || *got != "env-go" {
		t.Errorf("run environment = %v, want env-go kept", got)
	}
}
