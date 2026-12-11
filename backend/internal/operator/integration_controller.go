package operator

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	dv1 "github.com/runkora/kora/backend/internal/platform/declarative/v1alpha1"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	// Each integration package registers its Definition.
	_ "github.com/runkora/kora/backend/internal/platform/integrations/atlassian"
	_ "github.com/runkora/kora/backend/internal/platform/integrations/github"
	_ "github.com/runkora/kora/backend/internal/platform/integrations/gitlab"
	_ "github.com/runkora/kora/backend/internal/platform/integrations/plane"
	_ "github.com/runkora/kora/backend/internal/platform/integrations/slack"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const (
	// IntegrationLabel names the Integration that owns a projected resource.
	IntegrationLabel = "runkora.io/integration"

	managedByLabel = "app.kubernetes.io/managed-by"
	managedByValue = "kora-operator"

	// condProjected is true when every child exists with the current spec.
	condProjected = "Projected"

	reasonReady          = "Ready"
	reasonSecretNotFound = "SecretNotFound"
	reasonChildNotReady  = "ChildNotReady"

	// inNamespaceProviderEndpointsValue is the chart value behind AllowInNamespaceProviderEndpoints.
	inNamespaceProviderEndpointsValue = "integrations.allowInNamespaceProviderEndpoints"

	faultInvalidManifest = "invalid_manifest"
	faultNeedsSetup      = "needs_setup"
	faultOutOfSync       = "out_of_sync"
)

// integrationProblem is why an Integration is not Ready: the condition that
// is false, its reason and the fault the console shows.
type integrationProblem struct {
	condition string
	reason    string
	fault     IntegrationFault
}

func notAccepted(reason, cell, message string) *integrationProblem {
	return &integrationProblem{condAccepted, reason, IntegrationFault{Kind: faultInvalidManifest, Reason: cell, Message: message}}
}

func notProjected(reason, kind, cell, message string) *integrationProblem {
	return &integrationProblem{condProjected, reason, IntegrationFault{Kind: kind, Reason: cell, Message: message}}
}

// IntegrationReconciler projects an Integration into a TriggerSource, a
// Connection and an MCPServer it owns, and reports the outcome in status.
type IntegrationReconciler struct {
	client.Client
	Scheme   *runtime.Scheme
	Registry *IntegrationAggregator
	Logger   logging.Logger
	// AllowInNamespaceProviderEndpoints accepts a Service of the tenant
	// namespace as the API or sign-in endpoint. It is for development and
	// test clusters: the platform would send credentials into the tenant namespace.
	AllowInNamespaceProviderEndpoints bool
}

// Reconcile projects one Integration, writes its status and renders the registry.
func (r *IntegrationReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	integ := &Integration{}
	if err := r.Get(ctx, req.NamespacedName, integ); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, r.Registry.Sync(ctx, nil)
		}
		return ctrl.Result{}, fmt.Errorf("get Integration %s: %w", req.NamespacedName, err)
	}
	// A deleted Integration waits for its children to go. Writing them again would hold it.
	if !integ.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, r.Registry.Sync(ctx, nil)
	}
	before := integ.DeepCopy()
	problem, err := r.project(ctx, integ)
	if err != nil {
		return ctrl.Result{}, err
	}
	setIntegrationStatus(integ, problem)
	if err := r.Status().Patch(ctx, integ, client.MergeFrom(before)); err != nil {
		return ctrl.Result{}, fmt.Errorf("patch Integration %s status: %w", req.NamespacedName, err)
	}
	if err := r.Registry.Sync(ctx, integ); err != nil {
		return ctrl.Result{}, err
	}
	if problem != nil {
		return ctrl.Result{RequeueAfter: declaredRetry}, nil
	}
	return ctrl.Result{RequeueAfter: declaredResync}, nil
}

// project validates the Integration and writes its children. It returns the
// first problem, and fills status.children and status.webhookPath.
func (r *IntegrationReconciler) project(ctx context.Context, integ *Integration) (*integrationProblem, error) {
	served, err := servedNamespaces(ctx, r.Client)
	if err != nil {
		return nil, err
	}
	if _, ok := served[integ.Namespace]; !ok {
		return notAccepted(reasonUnknownTenant, "Tenant is unknown", fmt.Sprintf("Namespace %q belongs to no active tenant.", integ.Namespace)), nil
	}
	def, ok := integrations.ByProvider(integ.Spec.Provider)
	if !ok {
		return notAccepted(reasonInvalid, "Manifest is invalid", fmt.Sprintf("Provider %q is not an integration.", integ.Spec.Provider)), nil
	}
	spec := integ.contractSpec()
	if err = def.Validator.Validate(spec); err != nil {
		return notAccepted(reasonInvalid, "Manifest is invalid", strings.TrimPrefix(err.Error(), integrations.ErrInvalid.Error()+": ")+"."), nil
	}
	spec.DisplayName = cmp.Or(spec.DisplayName, def.Validator.Account(spec))
	pins, problem, err := r.pinEndpoints(ctx, integ)
	if err != nil || problem != nil {
		return problem, err
	}
	integ.Status.EndpointPins = pins

	want := integ.children(def, spec)
	for _, ref := range integ.secretRefs(def, spec, want.mcpServer) {
		if problem, err := r.checkSecret(ctx, integ.Namespace, ref); err != nil || problem != nil {
			return problem, err
		}
	}
	return r.writeChildren(ctx, integ, want)
}

// writeChildren creates or patches each child, removes an owned child the
// Integration no longer projects, and reports the first child that is not ready.
func (r *IntegrationReconciler) writeChildren(ctx context.Context, integ *Integration, want integrationChildren) (*integrationProblem, error) {
	key := metav1.ObjectMeta{Namespace: integ.Namespace, Name: integ.Name}
	ts, conn, srv := &dv1.TriggerSource{ObjectMeta: key}, &Connection{ObjectMeta: key}, &MCPServer{ObjectMeta: key}
	status, written := &integ.Status, IntegrationChildren{}
	steps := []struct {
		kind    string
		wanted  bool
		obj     client.Object
		setSpec func()
		// named is the child's name in status, and next its name after this pass.
		named, next *string
	}{
		{"TriggerSource", want.triggerSource != nil, ts, func() { ts.Spec = *want.triggerSource }, &status.Children.TriggerSource, &written.TriggerSource},
		{"Connection", want.connection != nil, conn, func() { conn.Spec = *want.connection }, &status.Children.Connection, &written.Connection},
		{"MCPServer", want.mcpServer != nil, srv, func() { srv.Spec = *want.mcpServer }, &status.Children.MCPServer, &written.MCPServer},
	}
	for _, s := range steps {
		if !s.wanted {
			if err := r.removeOwned(ctx, integ, s.obj); err != nil {
				return nil, err
			}
			continue
		}
		problem, err := r.apply(ctx, integ, s.kind, s.obj, s.setSpec)
		if err != nil {
			return nil, err
		}
		if problem != nil {
			// Status stops naming a child whose name another resource holds.
			// A Trigger must not resolve through a source the Integration does not own.
			if problem.reason == reasonNameConflict {
				*s.named = ""
			}
			if status.Children.TriggerSource == "" {
				status.WebhookPath = ""
			}
			return problem, nil
		}
		*s.next = integ.Name
	}
	status.Children, status.WebhookPath = written, ts.Status.WebhookPath

	if written.TriggerSource != "" && !isReady(&ts.Status.Status) {
		return childNotReady("TriggerSource", ts.Name, ts.Status.Conditions), nil
	}
	if written.MCPServer != "" && srv.Status.Phase != MCPServerPhaseAggregated {
		return childNotReady("MCPServer", srv.Name, srv.Status.Conditions), nil
	}
	return nil, nil
}

// pinEndpoints verifies each Service a declared endpoint names and returns
// its ClusterIP by host. Only a ClusterIP Service with a selector is accepted:
// Kubernetes chooses its endpoints among the namespace's pods. An ExternalName
// Service or hand-written endpoints could point the name at another namespace.
func (r *IntegrationReconciler) pinEndpoints(ctx context.Context, integ *Integration) (map[string]string, *integrationProblem, error) {
	var pins map[string]string
	e := integ.Spec.Endpoints
	for _, f := range []struct {
		field, raw string
		// provider marks an endpoint kora calls with the integration's credentials.
		provider bool
	}{
		{"api", e.API, true}, {"oauthAuthorize", e.OAuthAuthorize, true}, {"oauthToken", e.OAuthToken, true}, {"mcp", e.MCP, false},
	} {
		u, err := url.Parse(f.raw)
		if f.raw == "" || err != nil || !integrations.InNamespaceService(u.Hostname(), integ.Namespace) {
			continue
		}
		if f.provider && !r.AllowInNamespaceProviderEndpoints {
			return nil, notAccepted(reasonInvalid, "Manifest is invalid", fmt.Sprintf(
				"spec.endpoints.%s names a Service of the namespace. The install allows that only with %s.", f.field, inNamespaceProviderEndpointsValue)), nil
		}
		host := integrations.PinKey(u.Hostname())
		name, _, _ := strings.Cut(host, ".")
		svc := &corev1.Service{}
		err = r.Get(ctx, client.ObjectKey{Namespace: integ.Namespace, Name: name}, svc)
		var reason string
		switch {
		case apierrors.IsNotFound(err):
			reason = "does not exist"
		case err != nil:
			return nil, nil, fmt.Errorf("get Service %s/%s: %w", integ.Namespace, name, err)
		case svc.Spec.Type != corev1.ServiceTypeClusterIP:
			reason = "is not of type ClusterIP"
		case len(svc.Spec.Selector) == 0:
			reason = "has no selector"
		case svc.Spec.ClusterIP == "" || svc.Spec.ClusterIP == corev1.ClusterIPNone:
			reason = "has no cluster IP"
		}
		if reason != "" {
			return nil, notAccepted(reasonInvalid, "Manifest is invalid", fmt.Sprintf("Service %s in spec.endpoints %s.", name, reason)), nil
		}
		if pins == nil {
			pins = map[string]string{}
		}
		pins[host] = svc.Spec.ClusterIP
	}
	return pins, nil, nil
}

// childNotReady reports a child that exists and is not ready, with the
// message of its first false condition.
func childNotReady(kind, name string, conditions []metav1.Condition) *integrationProblem {
	message := fmt.Sprintf("%s %q is not ready.", kind, name)
	for _, c := range conditions {
		if c.Status == metav1.ConditionFalse && c.Message != "" {
			message = fmt.Sprintf("%s %q is not ready: %s", kind, name, c.Message)
			break
		}
	}
	return notProjected(reasonChildNotReady, faultOutOfSync, kind+" is not ready", message)
}

// apply creates a child or patches the one this Integration owns. It never
// adopts: a name held by any other resource is a NameConflict.
func (r *IntegrationReconciler) apply(ctx context.Context, integ *Integration, kind string, obj client.Object, setSpec func()) (*integrationProblem, error) {
	c := client.WithFieldOwner(r.Client, managedByValue)
	err := r.Get(ctx, client.ObjectKeyFromObject(obj), obj)
	switch {
	case apierrors.IsNotFound(err):
		if err = r.setChild(integ, obj, setSpec); err == nil {
			err = c.Create(ctx, obj)
		}
	case err == nil && !metav1.IsControlledBy(obj, integ):
		return notProjected(reasonNameConflict, faultOutOfSync, "Name is taken",
			fmt.Sprintf("%s %q exists and does not belong to this integration.", kind, obj.GetName())), nil
	case err == nil:
		before := obj.DeepCopyObject().(client.Object)
		if err = r.setChild(integ, obj, setSpec); err == nil && !equality.Semantic.DeepEqual(before, obj) {
			// The lock refuses the patch when the object read above was replaced since.
			err = c.Patch(ctx, obj, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
		}
	}
	switch {
	case err == nil:
		return nil, nil
	case apierrors.IsForbidden(err) || apierrors.IsInvalid(err):
		// An admission refusal, such as a Connection that conflicts with another on the same host.
		return notProjected(reasonChildNotReady, faultOutOfSync, kind+" was refused",
			fmt.Sprintf("%s %q was refused: %s", kind, obj.GetName(), err.Error())), nil
	}
	return nil, fmt.Errorf("apply %s %s/%s: %w", kind, obj.GetNamespace(), obj.GetName(), err)
}

// setChild writes the spec, the labels, the repository annotation and the
// controller reference every child carries.
func (r *IntegrationReconciler) setChild(integ *Integration, obj client.Object, setSpec func()) error {
	setSpec()
	labels := maps.Clone(obj.GetLabels())
	if labels == nil {
		labels = map[string]string{}
	}
	labels[managedByLabel], labels[IntegrationLabel] = managedByValue, integ.Name
	obj.SetLabels(labels)
	annotations := maps.Clone(obj.GetAnnotations())
	delete(annotations, declarative.AnnotationRepository)
	if repo := integ.Annotations[declarative.AnnotationRepository]; repo != "" {
		if annotations == nil {
			annotations = map[string]string{}
		}
		annotations[declarative.AnnotationRepository] = repo
	}
	obj.SetAnnotations(annotations)
	return controllerutil.SetControllerReference(integ, obj, r.Scheme)
}

// removeOwned deletes a child the Integration no longer projects. The UID
// precondition keeps the delete off a resource created under the name since.
func (r *IntegrationReconciler) removeOwned(ctx context.Context, integ *Integration, obj client.Object) error {
	if err := r.Get(ctx, client.ObjectKeyFromObject(obj), obj); err != nil {
		return client.IgnoreNotFound(err)
	}
	if !metav1.IsControlledBy(obj, integ) {
		return nil
	}
	uid := obj.GetUID()
	return client.IgnoreNotFound(r.Delete(ctx, obj, client.Preconditions{UID: &uid}))
}

// checkSecret reports a referenced Secret that is missing, lacks the label
// that offers it to the operator, or lacks the key.
func (r *IntegrationReconciler) checkSecret(ctx context.Context, namespace string, ref integrationSecretRef) (*integrationProblem, error) {
	secret := &corev1.Secret{}
	err := r.Get(ctx, client.ObjectKey{Namespace: namespace, Name: ref.name}, secret)
	var message string
	switch {
	case apierrors.IsNotFound(err):
		message = fmt.Sprintf("Secret %s does not exist.", ref.name)
	case err != nil:
		return nil, fmt.Errorf("get Secret %s/%s: %w", namespace, ref.name, err)
	case !integrationMayRead(secret):
		message = fmt.Sprintf("Secret %s has no label %s=true.", ref.name, TriggerSourceSecretLabel)
	case len(secret.Data[ref.key]) == 0:
		message = fmt.Sprintf("Secret %s has no key %s.", ref.name, ref.key)
	default:
		return nil, nil
	}
	return notProjected(reasonSecretNotFound, faultNeedsSetup, ref.what+" is missing", message), nil
}

// setIntegrationStatus writes the conditions and the fault. A spec that is
// not accepted leaves Projected describing the children that still exist.
func setIntegrationStatus(integ *Integration, problem *integrationProblem) {
	s, gen := &integ.Status, integ.Generation
	s.ObservedGeneration = gen
	set := func(typ string, c metav1.Condition) {
		c.Type, c.ObservedGeneration = typ, gen
		meta.SetStatusCondition(&s.Conditions, c)
	}
	if problem == nil {
		s.Fault = nil
		set(condAccepted, condTrue(reasonAccepted, ""))
		set(condProjected, condTrue(reasonProjected, ""))
		set(condReady, condTrue(reasonReady, ""))
		return
	}
	s.Fault = &problem.fault
	failed := condFalse(problem.reason, problem.fault.Message)
	if problem.condition == condProjected {
		set(condAccepted, condTrue(reasonAccepted, ""))
	} else {
		// A refused spec keeps no verified endpoint: callers refuse an unpinned Service.
		s.EndpointPins = nil
	}
	set(problem.condition, failed)
	set(condReady, failed)
}

// integrationChildren are the child specs an Integration projects. A nil
// spec means no child of that kind.
type integrationChildren struct {
	triggerSource *dv1.TriggerSourceSpec
	connection    *ConnectionSpec
	mcpServer     *MCPServerSpec
}

// children builds the child specs from the definition's capabilities.
func (i *Integration) children(def integrations.Definition, spec integrations.Spec) integrationChildren {
	var out integrationChildren
	if def.Events != nil {
		out.triggerSource = triggerSourceSpec(def.Events, spec)
	}
	if c := connectionOf(def, spec); c.Adapter != "" {
		// The config holds strings, numbers and string maps only.
		config, _ := json.Marshal(c.Config)
		out.connection = &ConnectionSpec{
			Adapter: c.Adapter, BaseHost: c.BaseHost,
			SecretRef: c.Secret.Name, SecretKey: c.Secret.Key,
			Config: runtime.RawExtension{Raw: config},
		}
	}
	tools := i.Spec.Tools
	if def.Tools == nil || (tools != nil && tools.Enabled != nil && !*tools.Enabled) {
		return out
	}
	if endpoint := cmp.Or(spec.Endpoints.MCP, def.Tools.DefaultEndpoint(spec)); endpoint != "" {
		name, description := def.Tools.Server(spec)
		out.mcpServer = &MCPServerSpec{DisplayName: name, Description: description, Endpoint: endpoint}
		switch {
		case def.Tools.MintsFromConnection() && out.connection != nil:
			// The projected Connection carries the Integration's name.
			out.mcpServer.Auth = &MCPServerAuth{Connection: i.Name}
		case tools != nil && tools.Auth != nil && len(tools.Auth.Headers) > 0:
			out.mcpServer.Auth = &MCPServerAuth{Headers: tools.Auth.Headers}
		case spec.Endpoints.MCP == "" && def.Tools.DefaultCredential(spec) != nil:
			ref := def.Tools.DefaultCredential(spec)
			out.mcpServer.Auth = &MCPServerAuth{Headers: []MCPServerAuthHeader{{
				Name: "Authorization", Prefix: "Bearer ", SecretRef: MCPServerSecretRef{Name: ref.Name, Key: ref.Key},
			}}}
		}
		out.mcpServer.Headers = staticHeaders(def.Tools.StaticHeaders(spec), out.mcpServer.Auth)
	}
	return out
}

// connectionOf is the definition's connection, zero when it projects none.
func connectionOf(def integrations.Definition, spec integrations.Spec) integrations.ConnectionSpec {
	if def.Credentials == nil {
		return integrations.ConnectionSpec{}
	}
	return def.Credentials.Connection(spec)
}

// triggerSourceSpec is the projected TriggerSource, with the config of an
// Events that sets one.
func triggerSourceSpec(events integrations.Events, spec integrations.Spec) *dv1.TriggerSourceSpec {
	ref := events.SigningSecret(spec)
	ts := &dv1.TriggerSourceSpec{
		Provider:         events.TriggerProvider(),
		SigningSecretRef: dv1.SecretKeyRef{Name: ref.Name, Key: ref.Key},
		Enabled:          true,
	}
	if c, ok := events.(integrations.SourceConfigurer); ok {
		// The config holds strings only.
		config, _ := json.Marshal(c.SourceConfig(spec))
		ts.Config = &runtime.RawExtension{Raw: config}
	}
	return ts
}

// staticHeaders converts the definition's static headers. A header that the
// declared credential also sets is left out: the credential is the one sent.
func staticHeaders(headers []integrations.Header, auth *MCPServerAuth) []MCPServerHeader {
	var out []MCPServerHeader
	for _, h := range headers {
		if auth != nil && slices.ContainsFunc(auth.Headers, func(a MCPServerAuthHeader) bool { return strings.EqualFold(a.Name, h.Name) }) {
			continue
		}
		out = append(out, MCPServerHeader{Name: h.Name, Value: h.Value})
	}
	return out
}

// integrationSecretRef is one Secret key an Integration needs.
type integrationSecretRef struct {
	// what names the credential in a fault, such as "Signing secret".
	what      string
	name, key string
}

// integrationMayRead reports whether a Secret is offered to an Integration.
// The label is the opt-in a TriggerSource needs. Without it, a person who can
// declare an Integration could send any Secret of the namespace to an
// endpoint they choose.
func integrationMayRead(secret *corev1.Secret) bool {
	return secret.Labels[TriggerSourceSecretLabel] == "true"
}

// secretRefs lists every Secret key the Integration and its children read.
// mcp is the projected MCPServer, or nil.
func (i *Integration) secretRefs(def integrations.Definition, spec integrations.Spec, mcp *MCPServerSpec) []integrationSecretRef {
	var refs []integrationSecretRef
	if def.Events != nil {
		ref := def.Events.SigningSecret(spec)
		refs = append(refs, integrationSecretRef{what: "Signing secret", name: ref.Name, key: ref.Key})
	}
	// A missing bot token is reported as the bot token, ahead of the connection that carries it.
	if sl := i.Spec.Slack; sl != nil && sl.BotTokenRef != nil {
		refs = append(refs, integrationSecretRef{what: "Bot token", name: sl.BotTokenRef.Name, key: sl.BotTokenRef.Key})
	}
	if c := connectionOf(def, spec); c.Adapter != "" {
		refs = append(refs, integrationSecretRef{what: "Connection credential", name: c.Secret.Name, key: c.Secret.Key})
	}
	if al := i.Spec.AccountLinking; al != nil {
		refs = append(refs, integrationSecretRef{what: "Client secret", name: al.ClientSecretRef.Name, key: al.ClientSecretRef.Key})
	}
	if mcp != nil && mcp.Auth != nil {
		for _, h := range mcp.Auth.Headers {
			refs = append(refs, integrationSecretRef{what: "Tool credential", name: h.SecretRef.Name, key: h.SecretRef.Key})
		}
	}
	return refs
}

// contractSpec is the part of the resource a Definition reads.
func (i *Integration) contractSpec() integrations.Spec {
	s := i.Spec
	spec := integrations.Spec{
		Name:          i.Name,
		Namespace:     i.Namespace,
		DisplayName:   s.DisplayName,
		EmailMatching: s.AccountLinking != nil && s.AccountLinking.EmailMatching,
		Endpoints: integrations.Endpoints{
			API: s.Endpoints.API, OAuthAuthorize: s.Endpoints.OAuthAuthorize,
			OAuthToken: s.Endpoints.OAuthToken, MCP: s.Endpoints.MCP,
		},
		PlatformMCP: platformMCPServers[s.Provider].Endpoint,
	}
	ref := func(r dv1.SecretKeyRef) integrations.SecretKeyRef {
		return integrations.SecretKeyRef{Name: r.Name, Key: r.Key}
	}
	if gh := s.GitHub; gh != nil {
		spec.GitHub = &integrations.GitHubSpec{
			AppID: gh.AppID, InstallationID: gh.InstallationID, Owner: gh.Owner,
			PrivateKeyRef: ref(gh.PrivateKeyRef), WebhookSecretRef: ref(gh.WebhookSecretRef),
			Permissions: gh.Permissions,
		}
	}
	if sl := s.Slack; sl != nil {
		spec.Slack = &integrations.SlackSpec{TeamID: sl.TeamID, SigningSecretRef: ref(sl.SigningSecretRef)}
		if sl.BotTokenRef != nil {
			bot := ref(*sl.BotTokenRef)
			spec.Slack.BotTokenRef = &bot
		}
	}
	if p := s.Plane; p != nil {
		spec.Plane = &integrations.PlaneSpec{
			WorkspaceSlug: p.WorkspaceSlug, APITokenRef: ref(p.APITokenRef), WebhookSecretRef: ref(p.WebhookSecretRef),
		}
	}
	if g := s.GitLab; g != nil {
		spec.GitLab = &integrations.GitLabSpec{
			Group: g.Group, TokenRef: ref(g.TokenRef), WebhookSecretRef: ref(g.WebhookSecretRef),
			MCPToolsets: g.MCPToolsets,
		}
	}
	if a := s.Atlassian; a != nil {
		spec.Atlassian = &integrations.AtlassianSpec{
			Site: a.Site, CloudID: a.CloudID, APIKeyRef: ref(a.APIKeyRef), WebhookSecretRef: ref(a.WebhookSecretRef),
		}
	}
	return spec
}

// botTokenRef is the Secret key identity reads people's names and
// memberships with: the Slack bot token, the Plane workspace API token, the
// GitLab service account token or the Atlassian service account key. The
// Plane, GitLab and Atlassian credentials reach identity only with account
// linking on, the one case identity reads with them.
func (i *Integration) botTokenRef() *dv1.SecretKeyRef {
	switch {
	case i.Spec.Slack != nil:
		return i.Spec.Slack.BotTokenRef
	case i.Spec.Plane != nil && i.Spec.AccountLinking != nil:
		return &i.Spec.Plane.APITokenRef
	case i.Spec.GitLab != nil && i.Spec.AccountLinking != nil:
		return &i.Spec.GitLab.TokenRef
	case i.Spec.Atlassian != nil && i.Spec.AccountLinking != nil:
		return &i.Spec.Atlassian.APIKeyRef
	}
	return nil
}

// SetupWithManager reconciles an Integration when it changes, when a child
// changes, and when a labeled Secret or a Service in its namespace changes.
func (r *IntegrationReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		// Status updates reconcile too: the registry is rendered from every Integration's status.
		For(&Integration{}).
		Owns(&dv1.TriggerSource{}).
		Owns(&Connection{}).
		Owns(&MCPServer{}).
		Watches(&corev1.Secret{}, handler.EnqueueRequestsFromMapFunc(r.enqueueNamespace)).
		// A Service an endpoint names is verified again when it changes.
		Watches(&corev1.Service{}, handler.EnqueueRequestsFromMapFunc(r.enqueueNamespace)).
		Complete(r)
}

// enqueueNamespace maps a Secret or Service change to the Integrations in its
// namespace. The cache holds only Secrets labeled for a TriggerSource.
func (r *IntegrationReconciler) enqueueNamespace(ctx context.Context, obj client.Object) []reconcile.Request {
	list := &IntegrationList{}
	if err := r.List(ctx, list, client.InNamespace(obj.GetNamespace())); err != nil {
		r.Logger.Error(ctx, "list Integrations of a namespace", logging.Field{Key: "error", Value: err.Error()})
		return nil
	}
	reqs := make([]reconcile.Request, 0, len(list.Items))
	for i := range list.Items {
		reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&list.Items[i])})
	}
	return reqs
}
