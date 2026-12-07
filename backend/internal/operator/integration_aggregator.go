package operator

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	identityclient "github.com/runkora/kora/backend/internal/platform/clients/identity"
	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const (
	// integrationsConfigMapName is the registry other services mount.
	integrationsConfigMapName = "kora-integrations"
	integrationsConfigMapKey  = "integrations.json"
	// integrationSecretsName holds each integration's sign-in client secret
	// and bot token, for identity alone.
	integrationSecretsName = "kora-integration-secrets"
)

// integrationRegistryEntry is one element of integrations.json. It holds no
// secret value. A child the integration does not project is an empty string.
type integrationRegistryEntry struct {
	TenantID string `json:"tenant_id"`
	// Namespace and Name form the keys of the integration's values in kora-integration-secrets.
	Namespace     string `json:"namespace"`
	Name          string `json:"name"`
	UID           string `json:"uid"`
	Provider      string `json:"provider"`
	DisplayName   string `json:"display_name"`
	Repository    string `json:"repository"`
	TriggerSource string `json:"trigger_source"`
	Connection    string `json:"connection"`
	MCPServer     string `json:"mcp_server"`
	WebhookPath   string `json:"webhook_path"`
	// EndpointPins is status.endpointPins: the verified address of each in-namespace Service host.
	EndpointPins   map[string]string          `json:"endpoint_pins"`
	ReadySince     *metav1.Time               `json:"ready_since"`
	Fault          *IntegrationFault          `json:"fault"`
	AccountLinking *integrationAccountLinking `json:"account_linking"`
	// Feedback is spec.feedback.enabled for a provider that writes feedback,
	// and false for a refused spec.
	Feedback bool `json:"feedback"`
	// FeedbackAuthor is the provider's id of the account feedback writes as.
	FeedbackAuthor string `json:"feedback_author,omitempty"`
	// APIURL is the provider's API base URL after the declared override.
	APIURL string `json:"api_url"`
}

// integrationAccountLinking is the sign-in client identity links accounts with.
type integrationAccountLinking struct {
	ClientID        string `json:"client_id"`
	EmailMatching   bool   `json:"email_matching"`
	ExternalAccount string `json:"external_account"`
	AuthorizeURL    string `json:"authorize_url"`
	TokenURL        string `json:"token_url"`
	APIURL          string `json:"api_url"`
}

// IntegrationAggregator renders every active tenant's Integrations into the
// kora-integrations ConfigMap and the kora-integration-secrets Secret in the
// system namespace.
type IntegrationAggregator struct {
	client client.Client
	logger logging.Logger
	// mu serializes Sync. The start seed and the reconciles write the same
	// objects, and an unordered write could replace a newer status with an older one.
	mu sync.Mutex
	// SweepLinks tells identity which integrations a tenant has, and identity
	// removes the account links of every other one. Nil turns the sweep off.
	SweepLinks func(ctx context.Context, tenantID string, keep []identityclient.IntegrationRef) error
}

// NewIntegrationAggregator creates an IntegrationAggregator backed by c.
func NewIntegrationAggregator(c client.Client, logger logging.Logger) *IntegrationAggregator {
	return &IntegrationAggregator{client: c, logger: logger}
}

// Sync renders the registry and the secrets. current, when set, replaces the
// cached copy of the Integration just reconciled, whose status the cache may
// not hold yet.
func (a *IntegrationAggregator) Sync(ctx context.Context, current *Integration) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	served, err := servedNamespaces(ctx, a.client)
	if err != nil {
		return err
	}
	list := &IntegrationList{}
	if err = a.client.List(ctx, list); err != nil {
		return fmt.Errorf("list Integrations: %w", err)
	}
	items := list.Items
	if current != nil {
		items = slices.DeleteFunc(items, func(i Integration) bool { return i.UID == current.UID })
		items = append(items, *current)
	}
	slices.SortFunc(items, func(x, y Integration) int {
		return cmp.Or(cmp.Compare(served[x.Namespace], served[y.Namespace]), cmp.Compare(x.Name, y.Name))
	})

	entries := []integrationRegistryEntry{}
	secrets := map[string][]byte{}
	for i := range items {
		integ := &items[i]
		tenantID, ok := served[integ.Namespace]
		def, known := integrations.ByProvider(integ.Spec.Provider)
		if !ok || !known || !integ.DeletionTimestamp.IsZero() {
			continue
		}
		entry := integrationEntry(tenantID, integ, def)
		// A refused spec publishes no sign-in client: its endpoints are unchecked.
		if meta.IsStatusConditionFalse(integ.Status.Conditions, condAccepted) || def.Validator.Validate(integ.contractSpec()) != nil {
			entry.AccountLinking, entry.Feedback = nil, false
		} else if err = a.collectSecrets(ctx, integ, secrets); err != nil {
			return err
		}
		entries = append(entries, entry)
	}
	registry, err := json.Marshal(entries)
	if err != nil {
		return fmt.Errorf("marshal integration registry: %w", err)
	}

	cm := &corev1.ConfigMap{ObjectMeta: a.objectMeta(integrationsConfigMapName, "integrations")}
	if _, err := controllerutil.CreateOrPatch(ctx, a.client, cm, func() error {
		cm.Data = map[string]string{integrationsConfigMapKey: string(registry)}
		return nil
	}); err != nil {
		return fmt.Errorf("write %s ConfigMap: %w", integrationsConfigMapName, err)
	}
	secret := &corev1.Secret{ObjectMeta: a.objectMeta(integrationSecretsName, "integration-secrets")}
	if _, err := controllerutil.CreateOrPatch(ctx, a.client, secret, func() error {
		secret.Data = secrets
		return nil
	}); err != nil {
		return fmt.Errorf("write %s Secret: %w", integrationSecretsName, err)
	}
	a.sweepLinks(ctx, served, items)
	return nil
}

// sweepLinks sends each served tenant's integrations to identity. A tenant
// with none is sent too: its last integration may have just been deleted. An
// Integration the registry leaves out for its provider is kept: only a deleted
// resource loses its links. A failed call is logged, and the next sync sends
// the list again.
func (a *IntegrationAggregator) sweepLinks(ctx context.Context, served map[string]string, items []Integration) {
	if a.SweepLinks == nil {
		return
	}
	keep := map[string][]identityclient.IntegrationRef{}
	for _, tenantID := range served {
		keep[tenantID] = []identityclient.IntegrationRef{}
	}
	for i := range items {
		integ := &items[i]
		if tenantID, ok := served[integ.Namespace]; ok && integ.DeletionTimestamp.IsZero() {
			keep[tenantID] = append(keep[tenantID], identityclient.IntegrationRef{Name: integ.Name, UID: string(integ.UID)})
		}
	}
	for tenantID, refs := range keep {
		if err := a.SweepLinks(ctx, tenantID, refs); err != nil {
			a.logger.Warn(ctx, "integration account link sweep failed",
				logging.Field{Key: "tenant_id", Value: tenantID}, logging.Field{Key: "error", Value: err.Error()})
		}
	}
}

func (a *IntegrationAggregator) objectMeta(name, component string) metav1.ObjectMeta {
	return metav1.ObjectMeta{
		Namespace: systemNamespace,
		Name:      name,
		Labels:    map[string]string{managedByLabel: managedByValue, "runkora.io/component": component},
	}
}

// integrationEntry builds one entry from the resource and its status.
func integrationEntry(tenantID string, integ *Integration, def integrations.Definition) integrationRegistryEntry {
	spec := integ.contractSpec()
	account := def.Validator.Account(spec)
	entry := integrationRegistryEntry{
		TenantID:      tenantID,
		Namespace:     integ.Namespace,
		Name:          integ.Name,
		UID:           string(integ.UID),
		Provider:      integ.Spec.Provider,
		DisplayName:   cmp.Or(integ.Spec.DisplayName, account),
		Repository:    integ.Annotations[declarative.AnnotationRepository],
		TriggerSource: integ.Status.Children.TriggerSource,
		Connection:    integ.Status.Children.Connection,
		MCPServer:     integ.Status.Children.MCPServer,
		WebhookPath:   integ.Status.WebhookPath,
		EndpointPins:  integ.Status.EndpointPins,
		Fault:         integ.Status.Fault,
	}
	if def.Feedback != nil {
		feedback := integ.Spec.Feedback
		entry.Feedback = feedback == nil || feedback.Enabled == nil || *feedback.Enabled
		entry.FeedbackAuthor = def.Feedback.Author(spec)
	}
	if def.Accounts != nil {
		entry.APIURL = def.Accounts.OAuth(spec.Endpoints).APIURL
	}
	if ready := meta.FindStatusCondition(integ.Status.Conditions, condReady); ready != nil && ready.Status == metav1.ConditionTrue {
		entry.ReadySince = &ready.LastTransitionTime
	}
	if al := integ.Spec.AccountLinking; al != nil && def.Accounts != nil {
		oauth := def.Accounts.OAuth(spec.Endpoints)
		entry.AccountLinking = &integrationAccountLinking{
			ClientID:        al.ClientID,
			EmailMatching:   al.EmailMatching,
			ExternalAccount: integrations.LinkAccount(def, spec),
			AuthorizeURL:    oauth.AuthorizeURL,
			TokenURL:        oauth.TokenURL,
			APIURL:          oauth.APIURL,
		}
	}
	return entry
}

// collectSecrets copies the sign-in client secret and the bot token (the
// Slack bot token, the Plane workspace API token, the GitLab service account
// token or the Atlassian service account key) under
// <namespace>.<name>.client-secret and <namespace>.<name>.bot-token. A missing
// Secret or key, and a Secret without the opt-in label, is skipped: the
// Integration reports it as a fault.
func (a *IntegrationAggregator) collectSecrets(ctx context.Context, integ *Integration, out map[string][]byte) error {
	copyKey := func(suffix, name, key string) error {
		secret := &corev1.Secret{}
		if err := a.client.Get(ctx, client.ObjectKey{Namespace: integ.Namespace, Name: name}, secret); err != nil {
			if apierrors.IsNotFound(err) {
				return nil
			}
			return fmt.Errorf("get Secret %s/%s: %w", integ.Namespace, name, err)
		}
		if v := secret.Data[key]; len(v) > 0 && integrationMayRead(secret) {
			out[integ.Namespace+"."+integ.Name+"."+suffix] = v
		}
		return nil
	}
	if al := integ.Spec.AccountLinking; al != nil {
		if err := copyKey("client-secret", al.ClientSecretRef.Name, al.ClientSecretRef.Key); err != nil {
			return err
		}
	}
	if bot := integ.botTokenRef(); bot != nil {
		return copyKey("bot-token", bot.Name, bot.Key)
	}
	return nil
}
