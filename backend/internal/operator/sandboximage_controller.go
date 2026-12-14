// The SandboxImage reconciler validates each registered sandbox image from its
// registry config. It pins the digest and keeps a pre-pull DaemonSet for images
// marked warm. See docs/adr/2026-10-03-sandbox-environments.md.
package operator

import (
	"context"
	"errors"
	"fmt"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/runkora/kora/backend/internal/operator/preflight"
	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/logging"
	si "github.com/runkora/kora/backend/internal/platform/sandboximages/v1alpha1"
)

// Warm condition reasons.
const (
	reasonWarmDisabled = "Disabled"
	reasonWarmNotValid = "NotValid"
	reasonWarmPulling  = "Pulling"
	reasonWarmPulled   = "Pulled"
)

// warmerComponent labels every pre-pull DaemonSet. The operator caches only DaemonSets with it.
const warmerComponent = "sandbox-image-warmer"

// labelSandboxImage names the SandboxImage a warmer pod pulls.
const labelSandboxImage = "runkora.io/sandbox-image"

// registryReadTimeout bounds one registry read.
const registryReadTimeout = 30 * time.Second

// sandboxImageWorkers is how many images reconcile in parallel.
const sandboxImageWorkers = 4

// registryRetry bounds the wait before re-reading an image whose first read failed.
const registryRetry = 30 * time.Second

// errPullSecret marks a pull secret the operator could not read.
var errPullSecret = errors.New("pull secret unreadable")

// sandboxImageClient is what the reconciler calls on the API server.
type sandboxImageClient interface {
	Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error
	List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error
	Apply(ctx context.Context, obj runtime.ApplyConfiguration, opts ...client.ApplyOption) error
	Delete(ctx context.Context, obj client.Object, opts ...client.DeleteOption) error
	Status() client.SubResourceWriter
}

// WarmerPlacement is the sandbox workload placement that pre-pull pods run in.
type WarmerPlacement struct {
	NodeSelector              map[string]string                 `json:"nodeSelector,omitempty"`
	Tolerations               []corev1.Toleration               `json:"tolerations,omitempty"`
	Affinity                  *corev1.Affinity                  `json:"affinity,omitempty"`
	TopologySpreadConstraints []corev1.TopologySpreadConstraint `json:"topologySpreadConstraints,omitempty"`
	PriorityClassName         string                            `json:"priorityClassName,omitempty"`
}

// WarmerSidecars names the sidecar images a warmer pulls next to its sandbox image.
// A sandbox pod on a fresh node then starts without pulling them. An empty field is skipped.
type WarmerSidecars struct {
	IdentityProxy string
	OPA           string
	// Istio reads the istio-proxy image from the Istio injector. Nil skips it.
	Istio func(context.Context) (preflight.ProxyImage, error)
}

// SandboxImageReconciler validates SandboxImages and warms the valid ones that ask for it.
type SandboxImageReconciler struct {
	Client   sandboxImageClient
	Scheme   *runtime.Scheme
	Registry registryReader
	Logger   logging.Logger
	// PullSecrets are the install-wide pull secrets replicated into every tenant namespace.
	PullSecrets []string
	Placement   WarmerPlacement
	Sidecars    WarmerSidecars
	// Resync is how often each image is read again. New sandboxes pick up a moved tag after the read.
	Resync time.Duration
}

// Reconcile reads one SandboxImage from its registry and converges its status and DaemonSet.
func (r *SandboxImageReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	img := &si.SandboxImage{}
	if err := r.Client.Get(ctx, req.NamespacedName, img); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, fmt.Errorf("get SandboxImage %q: %w", req.NamespacedName, err)
	}
	if tenant, err := r.inTenantNamespace(ctx, img); err != nil || !tenant {
		return ctrl.Result{}, err
	}
	before := img.DeepCopy()
	img.Status.ObservedGeneration = img.Generation

	cfg, reason, message, err := r.inspect(ctx, img)
	switch {
	case err != nil && img.Valid():
		// A registry outage keeps an accepted image in service with its pinned digest.
		r.Logger.Warn(ctx, "re-reading a sandbox image failed; keeping its pinned digest",
			logging.Field{Key: "sandbox_image", Value: req.String()},
			logging.Field{Key: "error", Value: err.Error()},
		)
		if warmErr := r.reconcileWarmer(ctx, img); warmErr != nil {
			return ctrl.Result{}, warmErr
		}
		return ctrl.Result{RequeueAfter: registryRetry}, r.patchStatus(ctx, before, img)
	case err != nil && img.Rejected():
		// A registry outage keeps a rejection, so provisioning still refuses the image.
		return ctrl.Result{RequeueAfter: registryRetry}, r.patchStatus(ctx, before, img)
	case err != nil:
		// The image the spec names has not been read. It stays unusable and is read again soon.
		setCondition(img, si.ConditionValid, metav1.ConditionFalse, reason, err.Error())
		setCondition(img, si.ConditionWarm, metav1.ConditionFalse, reasonWarmNotValid, "the image is not valid")
		if delErr := r.deleteWarmer(ctx, img); delErr != nil {
			return ctrl.Result{}, delErr
		}
		return ctrl.Result{RequeueAfter: registryRetry}, r.patchStatus(ctx, before, img)
	}

	img.Status.Image = img.Spec.Image
	if reason != reasonValidated {
		img.Status.Digest = ""
		setCondition(img, si.ConditionValid, metav1.ConditionFalse, reason, message)
		setCondition(img, si.ConditionWarm, metav1.ConditionFalse, reasonWarmNotValid, "the image is not valid")
		if err := r.deleteWarmer(ctx, img); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: r.Resync}, r.patchStatus(ctx, before, img)
	}

	img.Status.Digest = cfg.Digest
	setCondition(img, si.ConditionValid, metav1.ConditionTrue, reasonValidated,
		fmt.Sprintf("built on kora-sandbox-base %s", cfg.Labels[si.BaseLabel]))
	if err := r.reconcileWarmer(ctx, img); err != nil {
		return ctrl.Result{}, err
	}
	return ctrl.Result{RequeueAfter: r.Resync}, r.patchStatus(ctx, before, img)
}

// inTenantNamespace reports whether img sits in a tenant namespace. Elsewhere a warmer
// would run without the tenant sidecars and the operator would read that namespace's Secrets.
func (r *SandboxImageReconciler) inTenantNamespace(ctx context.Context, img *si.SandboxImage) (bool, error) {
	ns := &corev1.Namespace{}
	if err := r.Client.Get(ctx, types.NamespacedName{Name: img.Namespace}, ns); err != nil {
		return false, fmt.Errorf("get namespace %q: %w", img.Namespace, err)
	}
	if ns.Labels[nsLabelRole] != "tenant" {
		r.Logger.Warn(ctx, "ignoring a SandboxImage outside a tenant namespace",
			logging.Field{Key: "sandbox_image", Value: img.Namespace + "/" + img.Name})
		return false, nil
	}
	return true, nil
}

// tenantOf returns the KoraTenant that owns the namespace, found through the
// tenant label the operator puts on it. It returns nil when the namespace
// names no tenant or the tenant is gone, which leaves the warmer on the
// install-wide placement.
func (r *SandboxImageReconciler) tenantOf(ctx context.Context, namespace string) (*KoraTenant, error) {
	ns := &corev1.Namespace{}
	if err := r.Client.Get(ctx, types.NamespacedName{Name: namespace}, ns); err != nil {
		return nil, fmt.Errorf("get namespace %q: %w", namespace, err)
	}
	name := ns.Labels[nsLabelTenant]
	if name == "" {
		return nil, nil
	}
	tenant := &KoraTenant{}
	if err := r.Client.Get(ctx, types.NamespacedName{Name: name}, tenant); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("get KoraTenant %q: %w", name, err)
	}
	return tenant, nil
}

// imagesOfTenant maps a KoraTenant to the SandboxImages in its namespaces, so a
// change to its placement reaches their warmers without waiting for the resync.
func (r *SandboxImageReconciler) imagesOfTenant(ctx context.Context, obj client.Object) []reconcile.Request {
	namespaces := &corev1.NamespaceList{}
	if err := r.Client.List(ctx, namespaces, client.MatchingLabels{nsLabelTenant: obj.GetName()}); err != nil {
		r.Logger.Warn(ctx, "list namespaces of a tenant to requeue its warmers failed",
			logging.Field{Key: "tenant", Value: obj.GetName()}, logging.Field{Key: "error", Value: err.Error()})
		return nil
	}
	var out []reconcile.Request
	for _, ns := range namespaces.Items {
		images := &si.SandboxImageList{}
		if err := r.Client.List(ctx, images, client.InNamespace(ns.Name)); err != nil {
			r.Logger.Warn(ctx, "list sandbox images of a tenant to requeue its warmers failed",
				logging.Field{Key: "namespace", Value: ns.Name}, logging.Field{Key: "error", Value: err.Error()})
			continue
		}
		for _, img := range images.Items {
			out = append(out, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: img.Namespace, Name: img.Name}})
		}
	}
	return out
}

// inspect reads the image config and judges it. The returned error is a
// registry or pull secret failure. reason and message describe it for status.
func (r *SandboxImageReconciler) inspect(ctx context.Context, img *si.SandboxImage) (imageConfig, string, string, error) {
	auth, err := r.dockerConfigs(ctx, img)
	if err != nil {
		return imageConfig{}, reasonPullSecretError, "", err
	}
	readCtx, cancel := context.WithTimeout(ctx, registryReadTimeout)
	defer cancel()
	cfg, err := r.Registry.Read(readCtx, img.Spec.Image, auth)
	if err != nil {
		return imageConfig{}, reasonRegistryError, "", err
	}
	if reason, message := validateImageConfig(cfg); reason != "" {
		return cfg, reason, message, nil
	}
	return cfg, reasonValidated, "", nil
}

// dockerConfigs reads the image's own pull secret and the install's. The
// image's secret must exist. An install secret not yet replicated is skipped.
func (r *SandboxImageReconciler) dockerConfigs(ctx context.Context, img *si.SandboxImage) ([]dockerConfig, error) {
	var out []dockerConfig
	read := func(name string, required bool) error {
		sec := &corev1.Secret{}
		err := r.Client.Get(ctx, types.NamespacedName{Namespace: img.Namespace, Name: name}, sec)
		if apierrors.IsNotFound(err) && !required {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%w: %s: %w", errPullSecret, name, err)
		}
		c, err := parseDockerConfig(sec.Data[corev1.DockerConfigJsonKey])
		if err != nil {
			return fmt.Errorf("%w: %s: %w", errPullSecret, name, err)
		}
		out = append(out, c)
		return nil
	}
	if ref := img.Spec.PullSecretRef; ref != nil {
		if err := read(ref.Name, true); err != nil {
			return nil, err
		}
	}
	for _, name := range r.PullSecrets {
		if err := read(name, false); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// appliedPlacement is the tenant placement the operator applies: none when the
// tenant declares none or placementRefusal rejects it. The registry and the pools
// drop a refused placement the same way, and applying it to the warmer would make
// the API server reject the DaemonSet on every pass.
func appliedPlacement(tenant *KoraTenant) declarative.Placement {
	if tenant == nil || tenant.Spec.Placement == nil || placementRefusal(tenant.Spec.Placement) != "" {
		return declarative.Placement{}
	}
	return *tenant.Spec.Placement
}

// reconcileWarmer keeps a DaemonSet pulling the image when it is marked warm.
func (r *SandboxImageReconciler) reconcileWarmer(ctx context.Context, img *si.SandboxImage) error {
	if !img.Spec.Warm {
		setCondition(img, si.ConditionWarm, metav1.ConditionFalse, reasonWarmDisabled, "spec.warm is false")
		return r.deleteWarmer(ctx, img)
	}
	tenant, err := r.tenantOf(ctx, img.Namespace)
	if err != nil {
		return err
	}
	placement := appliedPlacement(tenant)
	if !placement.WarmingEnabled() {
		setCondition(img, si.ConditionWarm, metav1.ConditionFalse, reasonWarmDisabled, "the tenant's placement.warming.enabled is false")
		return r.deleteWarmer(ctx, img)
	}
	istio, err := r.istioProxyImage(ctx)
	if err != nil {
		return err
	}
	ds := r.warmerDaemonSet(img, istio, placement)
	if err := controllerutil.SetControllerReference(img, ds, r.Scheme); err != nil {
		return fmt.Errorf("own DaemonSet for %q: %w", img.Name, err)
	}
	if err := r.applyWarmer(ctx, ds); err != nil {
		return err
	}
	live := &appsv1.DaemonSet{}
	if err := r.Client.Get(ctx, client.ObjectKeyFromObject(ds), live); err != nil {
		if !apierrors.IsNotFound(err) {
			return fmt.Errorf("get DaemonSet %q: %w", ds.Name, err)
		}
		// The cache has not seen the DaemonSet just created. Its status event reconciles again.
		setCondition(img, si.ConditionWarm, metav1.ConditionFalse, reasonWarmPulling, "the warmer is starting")
		return nil
	}
	st := live.Status
	current := st.ObservedGeneration >= live.Generation && st.UpdatedNumberScheduled == st.DesiredNumberScheduled
	if current && st.DesiredNumberScheduled > 0 && st.NumberReady == st.DesiredNumberScheduled {
		setCondition(img, si.ConditionWarm, metav1.ConditionTrue, reasonWarmPulled,
			fmt.Sprintf("pulled on %d node(s)", st.DesiredNumberScheduled))
		return nil
	}
	setCondition(img, si.ConditionWarm, metav1.ConditionFalse, reasonWarmPulling,
		fmt.Sprintf("ready on %d of %d node(s)", st.NumberReady, st.DesiredNumberScheduled))
	return nil
}

// applyWarmer server-side applies the warmer as kora-operator. A field the
// operator applied before and omits from this apply is removed.
func (r *SandboxImageReconciler) applyWarmer(ctx context.Context, ds *appsv1.DaemonSet) error {
	u, err := runtime.DefaultUnstructuredConverter.ToUnstructured(ds)
	if err != nil {
		return fmt.Errorf("convert DaemonSet %q: %w", ds.Name, err)
	}
	delete(u, "status")
	unstructured.RemoveNestedField(u, "metadata", "creationTimestamp")
	cfg := client.ApplyConfigurationFromUnstructured(&unstructured.Unstructured{Object: u})
	if err := r.Client.Apply(ctx, cfg, client.FieldOwner("kora-operator"), client.ForceOwnership); err != nil {
		return fmt.Errorf("apply DaemonSet %q in %q: %w", ds.Name, ds.Namespace, err)
	}
	return nil
}

func (r *SandboxImageReconciler) deleteWarmer(ctx context.Context, img *si.SandboxImage) error {
	ds := &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: warmerName(img), Namespace: img.Namespace}}
	if err := r.Client.Delete(ctx, ds); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("delete DaemonSet %q: %w", ds.Name, err)
	}
	return nil
}

func warmerName(img *si.SandboxImage) string { return "sandbox-image-" + img.Name }

// istioProxyImage returns the istio-proxy image to warm. An Istio without an
// injector or a proxy image leaves it out. Any other read error is returned.
func (r *SandboxImageReconciler) istioProxyImage(ctx context.Context) (preflight.ProxyImage, error) {
	if r.Sidecars.Istio == nil {
		return preflight.ProxyImage{}, nil
	}
	img, err := r.Sidecars.Istio(ctx)
	if errors.Is(err, preflight.ErrNoInjector) || errors.Is(err, preflight.ErrNoProxyImage) {
		return preflight.ProxyImage{}, nil
	}
	if err != nil {
		return preflight.ProxyImage{}, fmt.Errorf("read the istio-proxy image: %w", err)
	}
	return img, nil
}

// sidecarWarmers pulls each sidecar image in an init container. Each command
// exits at once: the pull is all the warmer needs.
func (r *SandboxImageReconciler) sidecarWarmers(istio string) []corev1.Container {
	var out []corev1.Container
	add := func(name, image string, command ...string) {
		if image == "" {
			return
		}
		out = append(out, corev1.Container{
			Name:            name,
			Image:           image,
			ImagePullPolicy: corev1.PullIfNotPresent,
			Command:         command,
			SecurityContext: restrictedContainerSecurityContext(si.SandboxUID),
			Resources:       warmerResources(),
		})
	}
	add("warm-istio-proxy", istio, "/usr/local/bin/pilot-agent", "version")
	add("warm-identity-proxy", r.Sidecars.IdentityProxy, "true")
	add("warm-opa", r.Sidecars.OPA, "/opa", "version")
	return out
}

func warmerResources() corev1.ResourceRequirements {
	return corev1.ResourceRequirements{
		Requests: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("10m"),
			corev1.ResourceMemory: resource.MustParse("16Mi"),
		},
		Limits: corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("32Mi")},
	}
}

// warmerDaemonSet idles one pod per sandbox node with the pinned image. Its init
// containers pull the sidecar images. The pod webhooks recognize its pods by their
// creator and inject no sidecars (docs/adr/2026-10-03-sandbox-environments.md, Amendment 4).
//
// The warmer runs where the tenant's sandboxes run: the tenant's node selector and
// tolerations lie over the install-wide warmer placement, the way kora-agents lays
// them over the sandbox workload placement
// (docs/adr/2026-12-07-tenant-limits-placement-and-usage.md, Decision 9).
func (r *SandboxImageReconciler) warmerDaemonSet(img *si.SandboxImage, istio preflight.ProxyImage, tenant declarative.Placement) *appsv1.DaemonSet {
	labels := map[string]string{
		"app.kubernetes.io/component":  warmerComponent,
		"app.kubernetes.io/managed-by": "kora-operator",
		labelSandboxImage:              img.Name,
	}
	// The pod webhook adds the install's pull secrets. The image's own and the
	// ones Istio adds to a sandbox pod for istio-proxy are added here.
	var pullSecrets []corev1.LocalObjectReference
	if ref := img.Spec.PullSecretRef; ref != nil {
		pullSecrets = []corev1.LocalObjectReference{{Name: ref.Name}}
	}
	for _, name := range istio.PullSecrets {
		if !hasPullSecret(pullSecrets, name) {
			pullSecrets = append(pullSecrets, corev1.LocalObjectReference{Name: name})
		}
	}
	uid := int64(si.SandboxUID)
	return &appsv1.DaemonSet{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "DaemonSet"},
		ObjectMeta: metav1.ObjectMeta{Name: warmerName(img), Namespace: img.Namespace, Labels: labels},
		Spec: appsv1.DaemonSetSpec{
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{labelSandboxImage: img.Name}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					AutomountServiceAccountToken:  new(false),
					EnableServiceLinks:            new(false),
					TerminationGracePeriodSeconds: new(int64(5)),
					ImagePullSecrets:              pullSecrets,
					NodeSelector:                  tenant.NodeSelectorOver(r.Placement.NodeSelector),
					Tolerations:                   tenant.TolerationsOver(r.Placement.Tolerations),
					Affinity:                      r.Placement.Affinity,
					TopologySpreadConstraints:     r.Placement.TopologySpreadConstraints,
					PriorityClassName:             r.Placement.PriorityClassName,
					SecurityContext: &corev1.PodSecurityContext{
						RunAsNonRoot:   new(true),
						RunAsUser:      &uid,
						RunAsGroup:     &uid,
						SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
					},
					InitContainers: r.sidecarWarmers(istio.Ref),
					Containers: []corev1.Container{{
						Name:            "warm",
						Image:           img.PinnedRef(),
						ImagePullPolicy: corev1.PullIfNotPresent,
						Command:         []string{"sleep", "infinity"},
						SecurityContext: restrictedContainerSecurityContext(si.SandboxUID),
						Resources:       warmerResources(),
					}},
				},
			},
		},
	}
}

func setCondition(img *si.SandboxImage, typ string, status metav1.ConditionStatus, reason, message string) {
	meta.SetStatusCondition(&img.Status.Conditions, metav1.Condition{
		Type:               typ,
		Status:             status,
		ObservedGeneration: img.Generation,
		Reason:             reason,
		Message:            message,
	})
}

// patchStatus writes the status only when it changed.
func (r *SandboxImageReconciler) patchStatus(ctx context.Context, before, after *si.SandboxImage) error {
	if equality.Semantic.DeepEqual(before.Status, after.Status) {
		return nil
	}
	if err := r.Client.Status().Patch(ctx, after, client.MergeFrom(before)); err != nil {
		return fmt.Errorf("patch SandboxImage %q status: %w", after.Name, err)
	}
	return nil
}

// WarmerSelector selects the DaemonSets the operator caches.
func WarmerSelector() labels.Selector {
	return labels.SelectorFromSet(labels.Set{"app.kubernetes.io/component": warmerComponent})
}

// SetupWithManager reconciles on spec changes and on changes to an owned DaemonSet.
func (r *SandboxImageReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&si.SandboxImage{}, builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Owns(&appsv1.DaemonSet{}).
		Watches(&KoraTenant{}, handler.EnqueueRequestsFromMapFunc(r.imagesOfTenant), builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		WithOptions(controller.Options{MaxConcurrentReconciles: sandboxImageWorkers}).
		Complete(r)
}
