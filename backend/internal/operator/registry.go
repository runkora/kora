package operator

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	sigsyaml "sigs.k8s.io/yaml"

	"github.com/runkora/kora/backend/internal/platform/claimbinding"
	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// registryFile is the in-memory representation of the docs/adr/2026-03-31-tenant-registration-and-oidc-provider-binding.md tenant registry
// YAML written to the kora-tenants ConfigMap. Marshaled via sigs.k8s.io/yaml
// so the output is consistent with how the identity service parses it.
type registryFile struct {
	Version string          `json:"version"`
	Tenants []registryEntry `json:"tenants"`
}

type registryEntry struct {
	ID           string              `json:"id"`
	Namespace    string              `json:"namespace"`
	DisplayName  string              `json:"displayName"`
	State        string              `json:"state"`
	OIDC         registryOIDC        `json:"oidc"`
	APIAuthoring string              `json:"apiAuthoring"`
	Budget       *declarative.Budget `json:"budget,omitempty"`
	// NamespaceRefused marks a tenant refused for a namespace conflict. It stays
	// listed for login, but never owns its namespace.
	NamespaceRefused bool                `json:"namespaceRefused,omitempty"`
	Events           *declarative.Events `json:"events,omitempty"`
	// Limits, Placement and Scheduling carry the tenant's ceilings, pod
	// placement and claim weight to the services that enforce them.
	Limits     *declarative.Limits     `json:"limits,omitempty"`
	Placement  *declarative.Placement  `json:"placement,omitempty"`
	Scheduling *declarative.Scheduling `json:"scheduling,omitempty"`
}

type registryOIDC struct {
	IssuerURL    string   `json:"issuerURL"`
	ClientID     string   `json:"clientID"`
	Scopes       []string `json:"scopes"`
	EmailDomains []string `json:"emailDomains,omitempty"`
	// ClaimBinding is omitted for tenants that route by issuer alone.
	ClaimBinding *claimbinding.Binding `json:"claimBinding,omitempty"`
}

const (
	// tenantsConfigMapName is the ConfigMap read by the identity service to
	// discover tenant OIDC providers. See docs/adr/2026-03-31-tenant-registration-and-oidc-provider-binding.md.
	tenantsConfigMapName = "kora-tenants"

	// tenantsConfigMapKey is the key within the ConfigMap that holds the YAML.
	tenantsConfigMapKey = "tenants.yaml"
)

// TenantRegistry manages the kora-tenants ConfigMap. It translates the set of
// active KoraTenant CRs into the docs/adr/2026-03-31-tenant-registration-and-oidc-provider-binding.md tenant registry YAML format that
// the identity service reads at startup and watches for changes via a file watcher.
//
// Registry operations are idempotent: calling Sync multiple times with the
// same tenant list is safe.
type TenantRegistry struct {
	client client.Client
	logger logging.Logger
}

// NewTenantRegistry creates a TenantRegistry backed by the provided client.
func NewTenantRegistry(c client.Client, logger logging.Logger) *TenantRegistry {
	return &TenantRegistry{client: c, logger: logger}
}

// Sync rebuilds the kora-tenants ConfigMap from the current list of
// KoraTenant CRs. It creates the ConfigMap if absent and patches it if
// the content has changed.
func (r *TenantRegistry) Sync(ctx context.Context) error {
	list := &KoraTenantList{}
	if err := r.client.List(ctx, list); err != nil {
		return fmt.Errorf("list KoraTenants: %w", err)
	}
	tenants := list.Items

	yaml, err := r.buildRegistryYAML(tenants)
	if err != nil {
		return fmt.Errorf("build tenant registry: %w", err)
	}

	existing := &corev1.ConfigMap{}
	getErr := r.client.Get(ctx, client.ObjectKey{
		Namespace: systemNamespace,
		Name:      tenantsConfigMapName,
	}, existing)

	switch {
	case apierrors.IsNotFound(getErr):
		return r.createConfigMap(ctx, yaml)
	case getErr != nil:
		return fmt.Errorf("get %s ConfigMap: %w", tenantsConfigMapName, getErr)
	default:
		if existing.Data[tenantsConfigMapKey] == yaml {
			r.logger.Debug(ctx, "tenant registry unchanged, skipping update")
			return nil
		}
		return r.updateConfigMap(ctx, existing, yaml)
	}
}

// -----------------------------------------------------------------------------
// private helpers
// -----------------------------------------------------------------------------

// buildRegistryYAML produces the docs/adr/2026-03-31-tenant-registration-and-oidc-provider-binding.md tenant registry YAML that the
// identity service parses. The format must remain stable: the identity
// service owns the schema; the operator only writes it.
//
// Only active tenants are listed. A tenant whose email domain conflicts with an
// older tenant's is left out, so the identity service never sees an overlap.
func (r *TenantRegistry) buildRegistryYAML(tenants []KoraTenant) (string, error) {
	entries := make([]registryEntry, 0, len(tenants))
	for i := range tenants {
		t := &tenants[i]
		if !t.Spec.Active || emailDomainConflict(t, tenants) != "" {
			continue
		}
		scopes := t.Spec.OIDC.Scopes
		if len(scopes) == 0 {
			scopes = []string{"openid", "profile", "email"}
		}
		placement := t.Spec.Placement
		if placementRefusal(placement) != "" {
			placement = nil
		}
		entries = append(entries, registryEntry{
			ID:          t.Name,
			Namespace:   tenantNamespace(t),
			DisplayName: t.Spec.DisplayName,
			State:       "active",
			OIDC: registryOIDC{
				IssuerURL:    t.Spec.OIDC.IssuerURL,
				ClientID:     t.Spec.OIDC.ClientID,
				Scopes:       scopes,
				EmailDomains: t.Spec.OIDC.EmailDomains,
				ClaimBinding: claimTenant(t).Binding,
			},
			APIAuthoring: t.Spec.APIAuthoring,
			Budget:       t.Spec.Budget,

			NamespaceRefused: namespaceConflict(t, tenants) != "",
			Events:           t.Spec.Events,
			Limits:           t.Spec.Limits,
			Placement:        placement,
			Scheduling:       t.Spec.Scheduling,
		})
	}

	out, err := sigsyaml.Marshal(registryFile{Version: "v1", Tenants: entries})
	if err != nil {
		return "", fmt.Errorf("marshal tenant registry: %w", err)
	}
	return string(out), nil
}

func (r *TenantRegistry) createConfigMap(ctx context.Context, yaml string) error {
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      tenantsConfigMapName,
			Namespace: systemNamespace,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "kora-operator",
				"runkora.io/component":         "tenant-registry",
			},
		},
		Data: map[string]string{
			tenantsConfigMapKey: yaml,
		},
	}
	if err := r.client.Create(ctx, cm); err != nil {
		return fmt.Errorf("create %s ConfigMap: %w", tenantsConfigMapName, err)
	}
	r.logger.Info(ctx, "created tenant registry ConfigMap",
		logging.Field{Key: "configmap", Value: tenantsConfigMapName},
		logging.Field{Key: "namespace", Value: systemNamespace},
	)
	return nil
}

func (r *TenantRegistry) updateConfigMap(ctx context.Context, existing *corev1.ConfigMap, yaml string) error {
	patch := client.MergeFrom(existing.DeepCopy())
	if existing.Data == nil {
		existing.Data = make(map[string]string)
	}
	existing.Data[tenantsConfigMapKey] = yaml

	if err := r.client.Patch(ctx, existing, patch); err != nil {
		return fmt.Errorf("patch %s ConfigMap: %w", tenantsConfigMapName, err)
	}
	r.logger.Info(ctx, "updated tenant registry ConfigMap",
		logging.Field{Key: "configmap", Value: tenantsConfigMapName},
		logging.Field{Key: "namespace", Value: systemNamespace},
	)
	return nil
}
