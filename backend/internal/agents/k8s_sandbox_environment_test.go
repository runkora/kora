package agents

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/runkora/kora/backend/internal/agents/sandbox/runfs"
)

// testSandboxSpec is the built-in default environment on the base image.
func testSandboxSpec() SandboxSpec {
	return SandboxSpec{
		Environment: DefaultEnvironmentName,
		Image:       "ghcr.io/runkora/kora-sandbox-base@sha256:base",
		Size:        testSizes.Default,
	}
}

// The sandbox runs the environment's pinned image and size with sandbox-exec as
// its command. Its local disk sits at the run's local dir.
func TestSandboxPod_Standalone(t *testing.T) {
	p := podSecurityProvisioner()
	p.cfg.Standalone = true
	pod := buildTestSandboxPod(p, Run{ID: "run-1"}, "coder", "kora-tenant-acme", testSandboxSpec(), "token")
	_, proxy := pod.Annotations["proxy.istio.io/config"]
	_, exclude := pod.Annotations["traffic.sidecar.istio.io/excludeInboundPorts"]
	if pod.Spec.ServiceAccountName != "sandbox" || proxy || exclude {
		t.Fatalf("account %q, annotations %v", pod.Spec.ServiceAccountName, pod.Annotations)
	}
}

func TestSandboxPod_FromEnvironment(t *testing.T) {
	spec := SandboxSpec{
		EnvironmentID: "env-go",
		Environment:   "go",
		Image:         "ghcr.io/acme/go@sha256:abc",
		PullSecret:    "acme-pull",
		Size:          EnvironmentSize{CPU: "4", Memory: "8Gi", Disk: "20Gi"},
	}
	pod := buildTestSandboxPod(podSecurityProvisioner(), Run{ID: "run-1"}, "coder", "kora-tenant-acme", spec, "token")
	c := pod.Spec.Containers[0]

	if c.Image != spec.Image || c.ImagePullPolicy != corev1.PullIfNotPresent {
		t.Errorf("image %s with %s, want %s with IfNotPresent", c.Image, c.ImagePullPolicy, spec.Image)
	}
	if !slices.Equal(c.Command, []string{"/usr/local/bin/sandbox-exec"}) {
		t.Errorf("command = %v, want sandbox-exec", c.Command)
	}
	for name, want := range map[corev1.ResourceName]string{
		corev1.ResourceCPU:              "4",
		corev1.ResourceMemory:           "8Gi",
		corev1.ResourceEphemeralStorage: "21Gi",
	} {
		got := c.Resources.Limits[name]
		if got.Cmp(resource.MustParse(want)) != 0 {
			t.Errorf("limit %s = %s, want %s", name, got.String(), want)
		}
	}
	if pod.Annotations[annotationEnvironmentID] != "env-go" || pod.Annotations[annotationEnvironment] != "go" {
		t.Errorf("annotations = %v, want the environment", pod.Annotations)
	}
	if !slices.Contains(pod.Spec.ImagePullSecrets, corev1.LocalObjectReference{Name: "acme-pull"}) {
		t.Errorf("pull secrets = %v, want the image's own", pod.Spec.ImagePullSecrets)
	}

	var local *corev1.Volume
	for i := range pod.Spec.Volumes {
		if pod.Spec.Volumes[i].Name == localDiskVolume {
			local = &pod.Spec.Volumes[i]
		}
	}
	if local == nil || local.EmptyDir == nil || local.EmptyDir.SizeLimit.Cmp(resource.MustParse("20Gi")) != 0 {
		t.Fatalf("local disk volume = %+v, want a 20Gi emptyDir", local)
	}
	if !slices.ContainsFunc(c.VolumeMounts, func(m corev1.VolumeMount) bool {
		return m.Name == localDiskVolume && m.MountPath == runfs.LocalDir("/workspaces/run-1") && m.SubPath == "home"
	}) {
		t.Errorf("mounts = %+v, want the local disk's home directory at the run's local dir", c.VolumeMounts)
	}
	// /tmp is the sandbox's TMPDIR, on the local disk rather than the shared workspace volume.
	if !slices.ContainsFunc(c.VolumeMounts, func(m corev1.VolumeMount) bool {
		return m.Name == localDiskVolume && m.MountPath == "/tmp" && m.SubPath == ".tmp"
	}) {
		t.Errorf("mounts = %+v, want /tmp on the local disk", c.VolumeMounts)
	}
}

// sessionManagerPod is the bound pod pool-a on node-a, whose workspace a run's sandbox mounts.
func sessionManagerPod(namespace string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "pool-a", Namespace: namespace, UID: "pool-a-uid"},
		Spec:       corev1.PodSpec{NodeName: "node-a"},
	}
}

// buildTestSandboxPod builds a sandbox pod from a spec the test knows is valid.
func buildTestSandboxPod(p *K8sProvisioner, run Run, slug, namespace string, spec SandboxSpec, token string) *corev1.Pod {
	pod, err := p.buildSandboxPod(run, slug, namespace, spec, token)
	if err != nil {
		panic(err)
	}
	return pod
}

// The sandbox reserves its size: requests equal limits, and ephemeral storage adds the scratch allowance to the disk.
func TestSandboxResources_RequestsEqualLimits(t *testing.T) {
	for _, tc := range []struct {
		size                       EnvironmentSize
		cpu, memory, ephemeralWant string
	}{
		{testSizes.Default, "2", "4Gi", "11Gi"},
		{EnvironmentSize{CPU: "50m", Memory: "128Mi", Disk: "1Gi"}, "50m", "128Mi", "2Gi"},
		{EnvironmentSize{CPU: "2500m", Memory: "12Gi", Disk: "15Gi"}, "2500m", "12Gi", "16Gi"},
	} {
		rr, err := sandboxResources(tc.size)
		if err != nil {
			t.Fatalf("size %+v: %v", tc.size, err)
		}
		want := map[corev1.ResourceName]string{
			corev1.ResourceCPU:              tc.cpu,
			corev1.ResourceMemory:           tc.memory,
			corev1.ResourceEphemeralStorage: tc.ephemeralWant,
		}
		for name, w := range want {
			wq := resource.MustParse(w)
			req, lim := rr.Requests[name], rr.Limits[name]
			if lim.Cmp(wq) != 0 {
				t.Errorf("size %+v: %s limit = %s, want %s", tc.size, name, lim.String(), w)
			}
			if req.Cmp(lim) != 0 {
				t.Errorf("size %+v: %s request = %s, want it equal to the limit %s", tc.size, name, req.String(), lim.String())
			}
		}
	}
}

// A size that is not a quantity is an error.
func TestSandboxPod_InvalidSizeIsAnError(t *testing.T) {
	for _, size := range []EnvironmentSize{
		{CPU: "lots", Memory: "1Gi", Disk: "1Gi"},
		{CPU: "1", Memory: "1Gi", Disk: "big"},
	} {
		spec := testSandboxSpec()
		spec.Size = size
		if _, err := podSecurityProvisioner().buildSandboxPod(Run{ID: "run-1"}, "coder", "ns", spec, "token"); !errors.Is(err, errSandboxSize) {
			t.Errorf("size %+v: err = %v, want errSandboxSize", size, err)
		}
	}
}

// A live sandbox is reused for its own environment and refused for another.
// Only replace_environment switches it.
func TestProvisionSandbox_LivePodInOtherEnvironment(t *testing.T) {
	node := SandboxSpec{EnvironmentID: "env-node", Environment: "node", Image: "ghcr.io/acme/node@sha256:abc", Size: testSizes.Default}
	goSpec := SandboxSpec{EnvironmentID: "env-go", Environment: "go", Image: "ghcr.io/acme/go@sha256:abc", Size: testSizes.Default}
	run := Run{ID: "run-1", PodName: "pool-a"}

	live := buildTestSandboxPod(podSecurityProvisioner(), run, "coder", "ns", node, "live-token")
	live.Status = corev1.PodStatus{
		Phase:      corev1.PodRunning,
		PodIP:      "10.0.0.7",
		Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
	}
	p := podSecurityProvisioner()
	p.client = fake.NewSimpleClientset(live, sessionManagerPod("ns"))

	if _, err := p.ProvisionSandbox(context.Background(), run, "coder", "ns", goSpec); !errors.Is(err, ErrEnvironmentSwitch) {
		t.Errorf("provision into go = %v, want ErrEnvironmentSwitch", err)
	}
	sb, err := p.ProvisionSandbox(context.Background(), run, "coder", "ns", node)
	if err != nil || sb.ExecToken != "live-token" || sb.Created {
		t.Errorf("provision into node = %+v, %v; want the live pod reused", sb, err)
	}
}

// A wait that ends on a pod the scheduler cannot place reports the scheduler's reason.
func TestWaitForPodReady_UnschedulableReportsReason(t *testing.T) {
	pending := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "sandbox-run-1", Namespace: "ns"},
		Status: corev1.PodStatus{Phase: corev1.PodPending, Conditions: []corev1.PodCondition{{
			Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: corev1.PodReasonUnschedulable,
			Message: "0/3 nodes are available: 3 Insufficient cpu.",
		}}},
	}
	p := podSecurityProvisioner()
	p.client = fake.NewSimpleClientset(pending)
	p.cfg.SandboxReadyWait = 10 * time.Millisecond

	_, err := p.waitForPodReady(context.Background(), "sandbox-run-1", "ns")
	if !errors.Is(err, errSandboxUnschedulable) || !strings.Contains(err.Error(), "Insufficient cpu") {
		t.Errorf("err = %v, want errSandboxUnschedulable with the scheduler's message", err)
	}

	pending.Status.Conditions[0].Status = corev1.ConditionTrue
	p.client = fake.NewSimpleClientset(pending)
	if _, err := p.waitForPodReady(context.Background(), "sandbox-run-1", "ns"); err == nil || errors.Is(err, errSandboxUnschedulable) {
		t.Errorf("err = %v, want a plain timeout for a scheduled pod", err)
	}
}

// A failed pod's error names the container that failed and why.
func TestWaitForPodReady_FailedReportsReason(t *testing.T) {
	failed := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "sandbox-run-1", Namespace: "ns"},
		Status: corev1.PodStatus{Phase: corev1.PodFailed, InitContainerStatuses: []corev1.ContainerStatus{{
			Name: "istio-validation",
			State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{
				Reason: "Error", Message: "pod is scheduled before the node is ready", ExitCode: 126,
			}},
		}}},
	}
	p := podSecurityProvisioner()
	p.client = fake.NewSimpleClientset(failed)

	_, err := p.waitForPodReady(context.Background(), "sandbox-run-1", "ns")
	if err == nil || !strings.Contains(err.Error(), "istio-validation") || !strings.Contains(err.Error(), "scheduled before the node is ready") {
		t.Errorf("err = %v, want the failed container and its message", err)
	}
}

// A scheduled pod that never becomes Ready reports its state, not a bare deadline.
func TestWaitForPodReady_NotReadyReportsState(t *testing.T) {
	t.Run("pending pod with an init container waiting", func(t *testing.T) {
		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "sandbox-run-1", Namespace: "ns"},
			Status: corev1.PodStatus{Phase: corev1.PodPending, InitContainerStatuses: []corev1.ContainerStatus{{
				Name:  "istio-init",
				State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "PodInitializing"}},
			}}},
		}
		p := podSecurityProvisioner()
		p.client = fake.NewSimpleClientset(pod)
		p.cfg.SandboxReadyWait = 10 * time.Millisecond

		_, err := p.waitForPodReady(context.Background(), "sandbox-run-1", "ns")
		ne, ok := errors.AsType[*notReadyError](err)
		if !ok || !errors.Is(err, errSandboxNotReady) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want a notReadyError wrapping the deadline", err)
		}
		if !strings.Contains(ne.detail, "Pending") || !strings.Contains(ne.detail, "PodInitializing") || !strings.Contains(ne.detail, "istio-init") {
			t.Errorf("detail = %q, want the phase and the container's waiting reason", ne.detail)
		}
	})

	t.Run("running pod with a sidecar not ready", func(t *testing.T) {
		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "sandbox-run-1", Namespace: "ns"},
			Status: corev1.PodStatus{Phase: corev1.PodRunning,
				Conditions: []corev1.PodCondition{{
					Type: corev1.PodReady, Status: corev1.ConditionFalse, Reason: "ContainersNotReady",
					Message: "containers with unready status: [istio-proxy]",
				}},
				ContainerStatuses: []corev1.ContainerStatus{{Name: "istio-proxy", Ready: false}},
			},
		}
		p := podSecurityProvisioner()
		p.client = fake.NewSimpleClientset(pod)
		p.cfg.SandboxReadyWait = 10 * time.Millisecond

		_, err := p.waitForPodReady(context.Background(), "sandbox-run-1", "ns")
		ne, ok := errors.AsType[*notReadyError](err)
		if !ok || !strings.Contains(ne.detail, "Running") || !strings.Contains(ne.detail, "istio-proxy") {
			t.Fatalf("err = %v, want the Ready condition's message naming istio-proxy", err)
		}
	})

	t.Run("unschedulable pod keeps its error", func(t *testing.T) {
		pod := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "sandbox-run-1", Namespace: "ns"},
			Status: corev1.PodStatus{Phase: corev1.PodPending, Conditions: []corev1.PodCondition{{
				Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Reason: corev1.PodReasonUnschedulable, Message: "0/3 nodes are available.",
			}}},
		}
		p := podSecurityProvisioner()
		p.client = fake.NewSimpleClientset(pod)
		p.cfg.SandboxReadyWait = 10 * time.Millisecond

		_, err := p.waitForPodReady(context.Background(), "sandbox-run-1", "ns")
		if !errors.Is(err, errSandboxUnschedulable) || errors.Is(err, errSandboxNotReady) {
			t.Errorf("err = %v, want unschedulableError", err)
		}
	})
}

// The detail holds no address: kubelet messages can name pod and node IPs.
func TestWaitForPodReady_NotReadyDetailHasNoAddress(t *testing.T) {
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "sandbox-run-1", Namespace: "ns"},
		Status: corev1.PodStatus{Phase: corev1.PodPending, PodIP: "10.9.9.9",
			Conditions: []corev1.PodCondition{{
				Type: corev1.PodReady, Status: corev1.ConditionFalse, Message: "probe failed at fd00::1234 port",
			}},
			ContainerStatuses: []corev1.ContainerStatus{{
				Name: "sandbox-exec",
				State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{
					Reason: "ImagePullBackOff", Message: "dial tcp 10.1.2.3:53: i/o timeout",
				}},
			}},
		},
	}
	p := podSecurityProvisioner()
	p.client = fake.NewSimpleClientset(pod)
	p.cfg.SandboxReadyWait = 10 * time.Millisecond

	_, err := p.waitForPodReady(context.Background(), "sandbox-run-1", "ns")
	ne, ok := errors.AsType[*notReadyError](err)
	if !ok {
		t.Fatalf("err = %v, want notReadyError", err)
	}
	for _, bad := range []string{"10.1.2.3", "10.9.9.9", "fd00::1234", ":53"} {
		if strings.Contains(ne.detail, bad) {
			t.Errorf("detail %q holds %q", ne.detail, bad)
		}
	}
	if !strings.Contains(ne.detail, "<ip>") || !strings.Contains(ne.detail, "ImagePullBackOff") {
		t.Errorf("detail = %q, want <ip> and the reason", ne.detail)
	}
}

func TestScrubAddresses(t *testing.T) {
	for in, want := range map[string]string{
		"dial tcp 10.1.2.3:53: timeout":     "dial tcp <ip>: timeout",
		"node 192.168.0.1 and 10.0.0.2":     "node <ip> and <ip>",
		"dial tcp [fd00::1]:443 refused":    "dial tcp <ip> refused",
		"peer 2001:db8::8a2e:370:7334 down": "peer <ip> down",
		"unready status: [istio-proxy]":     "unready status: [istio-proxy]",
		"image v1.2.3 pulled":               "image v1.2.3 pulled",
		"started at 12:30:45 today":         "started at 12:30:45 today",
		"loopback ::1 and fe80::1":          "loopback <ip> and <ip>",
		"full 2001:db8:0:0:0:0:0:1 here":    "full <ip> here",
		"no address here":                   "no address here",
	} {
		if got := scrubAddresses(in); got != want {
			t.Errorf("scrubAddresses(%q) = %q, want %q", in, got, want)
		}
	}
}
