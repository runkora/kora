// Static credentials for MCP servers: spec.auth validation, and the aggregated
// kora-system Secret the tool-gateway reads them from.
// See docs/adr/2026-10-22-mcp-server-static-credentials.md.
package operator

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"

	platformconns "github.com/runkora/kora/backend/internal/platform/connections"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// aggregatedMCPServerSecretsName is the kora-system Secret holding every
// MCPServer credential, keyed by mcpSecretKey.
const aggregatedMCPServerSecretsName = "kora-mcp-server-secrets"

var (
	// ErrMCPServerAuthWithForward is returned when spec.auth and
	// callerIdentity: forward are both set. Both would set Authorization.
	ErrMCPServerAuthWithForward = errors.New("spec.auth cannot be combined with callerIdentity: forward")
	// ErrMCPServerBadAuthHeader is returned for an invalid spec.auth header.
	ErrMCPServerBadAuthHeader = errors.New("invalid spec.auth header")
	// ErrMCPServerAuthBothSources is returned when spec.auth sets headers and a connection.
	ErrMCPServerAuthBothSources = errors.New("spec.auth takes exactly one of headers and connection")
	// ErrMCPServerBadHeader is returned for an invalid spec.headers entry.
	ErrMCPServerBadHeader = errors.New("invalid spec.headers entry")
	// ErrMCPServerBadAuthConnection is returned for a spec.auth.connection that cannot name a Connection.
	ErrMCPServerBadAuthConnection = errors.New("spec.auth.connection must be a Connection name")
	// ErrMCPServerConnectionNotOwned is returned when spec.auth.connection is
	// set on a server that is not the one an Integration projects beside that
	// Connection. A hand-written server could send the token to any endpoint.
	ErrMCPServerConnectionNotOwned = errors.New("spec.auth.connection is set only by an Integration")
	// ErrMCPServerQueryNotOwned is returned for an endpoint with a query string
	// that no Integration projects. Only a definition chooses such a query.
	ErrMCPServerQueryNotOwned = errors.New("spec.endpoint carries a query string only when an Integration projects it")
	// ErrMCPCredentialUnavailable is returned when a referenced Secret value
	// cannot be used. The server stays registered and its calls fail closed.
	ErrMCPCredentialUnavailable = errors.New("credential unavailable")
)

// validateMCPServerAuth checks spec.auth: one credential source, well formed.
func validateMCPServerAuth(spec MCPServerSpec) error {
	if spec.Auth == nil {
		return nil
	}
	if spec.CallerIdentity == CallerIdentityForward {
		return ErrMCPServerAuthWithForward
	}
	if spec.Auth.Connection != "" {
		if len(spec.Auth.Headers) > 0 {
			return ErrMCPServerAuthBothSources
		}
		if len(validation.IsDNS1123Label(spec.Auth.Connection)) > 0 {
			return ErrMCPServerBadAuthConnection
		}
		return nil
	}
	return validateMCPAuthHeaders(spec.Auth.Headers)
}

// validateMCPAuthHeaders checks spec.auth.headers. Errors carry header names only.
func validateMCPAuthHeaders(headers []MCPServerAuthHeader) error {
	if n := len(headers); n == 0 || n > platformconns.MaxAPIKeyHeaders {
		return fmt.Errorf("%w: spec.auth.headers must list 1 to %d headers", ErrMCPServerBadAuthHeader, platformconns.MaxAPIKeyHeaders)
	}
	seen := make(map[string]bool, len(headers))
	for _, h := range headers {
		lower := strings.ToLower(h.Name)
		switch {
		case len(h.Name) > platformconns.MaxHeaderNameLength:
			return fmt.Errorf("%w: a header name is over %d characters", ErrMCPServerBadAuthHeader, platformconns.MaxHeaderNameLength)
		case !platformconns.IsHeaderName(h.Name):
			return fmt.Errorf("%w: %q must use only letters, digits and hyphens", ErrMCPServerBadAuthHeader, h.Name)
		case platformconns.IsReservedHeader(h.Name):
			return fmt.Errorf("%w: %q is reserved", ErrMCPServerBadAuthHeader, h.Name)
		case seen[lower]:
			return fmt.Errorf("%w: %q is listed twice", ErrMCPServerBadAuthHeader, h.Name)
		case len(h.Prefix) > platformconns.MaxHeaderPrefixLength:
			return fmt.Errorf("%w: the prefix of %q is over %d characters", ErrMCPServerBadAuthHeader, h.Name, platformconns.MaxHeaderPrefixLength)
		case !platformconns.IsHeaderValue([]byte(h.Prefix)):
			return fmt.Errorf("%w: the prefix of %q contains a control character", ErrMCPServerBadAuthHeader, h.Name)
		case len(validation.IsDNS1123Subdomain(h.SecretRef.Name)) > 0 || len(validation.IsConfigMapKey(h.SecretRef.Key)) > 0:
			return fmt.Errorf("%w: %q needs a valid secretRef.name and secretRef.key", ErrMCPServerBadAuthHeader, h.Name)
		}
		seen[lower] = true
	}
	return nil
}

// maxMCPHeaderValueLength bounds a spec.headers value, as the CRD does.
const maxMCPHeaderValueLength = 1024

// validateMCPServerHeaders checks spec.headers. A credential header is refused
// by name: its value would sit in the registry ConfigMap. A header spec.auth
// sets is refused too, so the two never compete for one name.
func validateMCPServerHeaders(spec MCPServerSpec) error {
	if len(spec.Headers) > platformconns.MaxAPIKeyHeaders {
		return fmt.Errorf("%w: spec.headers lists more than %d headers", ErrMCPServerBadHeader, platformconns.MaxAPIKeyHeaders)
	}
	seen := map[string]bool{"authorization": true, "cookie": true}
	if spec.Auth != nil {
		for _, h := range spec.Auth.Headers {
			seen[strings.ToLower(h.Name)] = true
		}
	}
	for _, h := range spec.Headers {
		switch {
		case len(h.Name) > platformconns.MaxHeaderNameLength || !platformconns.IsHeaderName(h.Name):
			return fmt.Errorf("%w: %q must be at most %d letters, digits and hyphens", ErrMCPServerBadHeader, h.Name, platformconns.MaxHeaderNameLength)
		case platformconns.IsReservedHeader(h.Name):
			return fmt.Errorf("%w: %q is reserved", ErrMCPServerBadHeader, h.Name)
		case seen[strings.ToLower(h.Name)]:
			return fmt.Errorf("%w: %q is a credential header or is listed twice", ErrMCPServerBadHeader, h.Name)
		case len(h.Value) > maxMCPHeaderValueLength || !platformconns.IsHeaderValue([]byte(h.Value)):
			return fmt.Errorf("%w: the value of %q is over %d characters or contains a control character", ErrMCPServerBadHeader, h.Name, maxMCPHeaderValueLength)
		}
		seen[strings.ToLower(h.Name)] = true
	}
	return nil
}

// checkAuthConnectionOwner applies the same-owner rule to a server with
// spec.auth.connection: the server and the Connection are the pair one
// Integration projects now. An owner reference alone can be copied, and an
// edit can outlive a faulty Integration, so the specs are compared too.
func checkAuthConnectionOwner(ctx context.Context, c client.Reader, srv *MCPServer) error {
	if srv.Spec.Auth == nil || srv.Spec.Auth.Connection == "" {
		return nil
	}
	_, want, err := projection(ctx, c, srv)
	if err != nil {
		return err
	}
	if want == nil || want.mcpServer == nil || want.mcpServer.Auth == nil ||
		want.mcpServer.Auth.Connection != srv.Spec.Auth.Connection || want.mcpServer.Endpoint != srv.Spec.Endpoint {
		return ErrMCPServerConnectionNotOwned
	}
	conn := &Connection{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: srv.Namespace, Name: srv.Spec.Auth.Connection}, conn); err != nil {
		if apierrors.IsNotFound(err) {
			return ErrMCPServerConnectionNotOwned
		}
		return fmt.Errorf("get Connection %q: %w", srv.Spec.Auth.Connection, err)
	}
	if integ, err := projectedConnection(ctx, c, conn); err != nil || integ == nil {
		return cmp.Or(err, ErrMCPServerConnectionNotOwned)
	}
	return nil
}

// checkIntegrationRules applies the rules that need the owning Integration:
// a query string on the endpoint, then the same-owner rule.
func checkIntegrationRules(ctx context.Context, c client.Reader, srv *MCPServer) error {
	if err := checkEndpointQuery(ctx, c, srv); err != nil {
		return err
	}
	return checkAuthConnectionOwner(ctx, c, srv)
}

// refusedByIntegrationRules reports whether err marks the server invalid,
// as opposed to a failed read.
func refusedByIntegrationRules(err error) bool {
	return errors.Is(err, ErrMCPServerConnectionNotOwned) || errors.Is(err, ErrMCPServerQueryNotOwned)
}

// checkEndpointQuery accepts a query string only on the endpoint an
// Integration projects for this server now.
func checkEndpointQuery(ctx context.Context, c client.Reader, srv *MCPServer) error {
	if u, err := url.Parse(srv.Spec.Endpoint); err != nil || u.RawQuery == "" {
		return nil
	}
	_, want, err := projection(ctx, c, srv)
	if err != nil {
		return err
	}
	if want == nil || want.mcpServer == nil || want.mcpServer.Endpoint != srv.Spec.Endpoint {
		return ErrMCPServerQueryNotOwned
	}
	return nil
}

// projectedConnection returns the Integration that projects conn with its
// current spec, or nil. Only such a connection is minted from for an MCP
// server, and only it may carry api_base_url.
func projectedConnection(ctx context.Context, c client.Reader, conn *Connection) (*Integration, error) {
	integ, want, err := projection(ctx, c, conn)
	if err != nil || want == nil || want.connection == nil {
		return nil, err
	}
	w, have := want.connection, conn.Spec
	var wantConfig, haveConfig any
	if json.Unmarshal(rawConfig(w.Config), &wantConfig) != nil || json.Unmarshal(rawConfig(have.Config), &haveConfig) != nil {
		return nil, nil
	}
	if w.Adapter != have.Adapter || w.BaseHost != have.BaseHost || w.SecretRef != have.SecretRef ||
		w.SecretKey != have.SecretKey || !reflect.DeepEqual(wantConfig, haveConfig) {
		return nil, nil
	}
	return integ, nil
}

// projection returns the Integration controlling obj and the children it
// projects now. Both are nil when obj is not a child under the Integration's
// name, or when the Integration is gone, being deleted or invalid.
func projection(ctx context.Context, c client.Reader, obj client.Object) (*Integration, *integrationChildren, error) {
	owner := integrationOwner(obj)
	if owner == nil {
		return nil, nil, nil
	}
	integ := &Integration{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: obj.GetNamespace(), Name: owner.Name}, integ); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("get Integration %q: %w", owner.Name, err)
	}
	def, ok := integrations.ByProvider(integ.Spec.Provider)
	if integ.UID != owner.UID || !integ.DeletionTimestamp.IsZero() || !ok {
		return nil, nil, nil
	}
	spec := integ.contractSpec()
	if def.Validator.Validate(spec) != nil {
		return nil, nil, nil
	}
	spec.DisplayName = cmp.Or(spec.DisplayName, def.Validator.Account(spec))
	want := integ.children(def, spec)
	return integ, &want, nil
}

// integrationOwner returns the controller reference of a child that carries
// its Integration's name, or nil. A projected child always carries that name.
func integrationOwner(obj metav1.Object) *metav1.OwnerReference {
	owner := metav1.GetControllerOf(obj)
	if owner == nil || owner.Kind != "Integration" || owner.APIVersion != GroupVersion.String() || owner.Name != obj.GetName() {
		return nil
	}
	return owner
}

// mcpSecretKey is the aggregated Secret's data key for one header. Keying on
// the header name keeps a reordered list from sending a value under another
// header. Namespaces and header names have no dots, and names have no
// underscores, so the key is unique.
func mcpSecretKey(namespace, name, header string) string {
	return namespace + "." + strings.ReplaceAll(name, ".", "_") + "." + strings.ToLower(header)
}

// maxMCPCredentialSize bounds one value. Every value shares one Secret, which
// Kubernetes caps at 1 MiB.
const maxMCPCredentialSize = 4 << 10

// readMCPCredential returns the value for ref in namespace. An unusable value
// wraps ErrMCPCredentialUnavailable. No error carries the value.
func readMCPCredential(ctx context.Context, c client.Reader, namespace string, ref MCPServerSecretRef) ([]byte, error) {
	secret := &corev1.Secret{}
	if err := c.Get(ctx, client.ObjectKey{Namespace: namespace, Name: ref.Name}, secret); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("%w: Secret %q not found", ErrMCPCredentialUnavailable, ref.Name)
		}
		return nil, fmt.Errorf("read Secret %q: %w", ref.Name, err)
	}
	// Operator-managed Secrets, such as the copied registry pull secret, hold
	// platform credentials a tenant must not send to its own endpoint.
	if secret.Labels["app.kubernetes.io/managed-by"] == "kora-operator" {
		return nil, fmt.Errorf("%w: Secret %q is managed by the operator", ErrMCPCredentialUnavailable, ref.Name)
	}
	v, ok := secret.Data[ref.Key]
	if !ok {
		return nil, fmt.Errorf("%w: Secret %q has no key %q", ErrMCPCredentialUnavailable, ref.Name, ref.Key)
	}
	// Values written with echo or a heredoc end in a newline.
	v = bytes.TrimSuffix(bytes.TrimSuffix(v, []byte("\n")), []byte("\r"))
	if len(v) == 0 {
		return nil, fmt.Errorf("%w: Secret %q key %q is empty", ErrMCPCredentialUnavailable, ref.Name, ref.Key)
	}
	if len(v) > maxMCPCredentialSize {
		return nil, fmt.Errorf("%w: Secret %q key %q is over %d bytes", ErrMCPCredentialUnavailable, ref.Name, ref.Key, maxMCPCredentialSize)
	}
	if !platformconns.IsHeaderValue(v) {
		return nil, fmt.Errorf("%w: Secret %q key %q contains a control character", ErrMCPCredentialUnavailable, ref.Name, ref.Key)
	}
	return v, nil
}

// mcpCredentialStatus returns the first unavailable credential of srv, or nil.
func mcpCredentialStatus(ctx context.Context, c client.Reader, srv *MCPServer) error {
	if srv.Spec.Auth == nil {
		return nil
	}
	for _, h := range srv.Spec.Auth.Headers {
		if _, err := readMCPCredential(ctx, c, srv.Namespace, h.SecretRef); err != nil {
			return fmt.Errorf("header %q: %w", h.Name, err)
		}
	}
	return nil
}

// upsertMCPServerSecret creates or replaces the aggregated credentials Secret.
func (a *MCPServerAggregator) upsertMCPServerSecret(ctx context.Context, data map[string][]byte) error {
	existing := &corev1.Secret{}
	err := a.client.Get(ctx, client.ObjectKey{Namespace: systemNamespace, Name: aggregatedMCPServerSecretsName}, existing)
	switch {
	case apierrors.IsNotFound(err):
		s := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      aggregatedMCPServerSecretsName,
				Namespace: systemNamespace,
				Labels: map[string]string{
					"app.kubernetes.io/managed-by": "kora-operator",
					"runkora.io/component":         "mcp-server-secrets",
				},
			},
			Type: corev1.SecretTypeOpaque,
			Data: data,
		}
		if createErr := a.client.Create(ctx, s); createErr != nil {
			return fmt.Errorf("create %s Secret: %w", aggregatedMCPServerSecretsName, createErr)
		}
		return nil
	case err != nil:
		return fmt.Errorf("get %s Secret: %w", aggregatedMCPServerSecretsName, err)
	case dataEqual(existing.Data, data):
		return nil
	}
	// Two controllers share this aggregator. The lock turns a stale writer into
	// a conflict and requeue.
	patch := client.MergeFromWithOptions(existing.DeepCopy(), client.MergeFromWithOptimisticLock{})
	existing.Data = data
	if patchErr := a.client.Patch(ctx, existing, patch); patchErr != nil {
		return fmt.Errorf("patch %s Secret: %w", aggregatedMCPServerSecretsName, patchErr)
	}
	return nil
}
