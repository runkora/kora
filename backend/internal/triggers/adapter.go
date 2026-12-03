package triggers

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	// The integration packages register their definitions, and with them their adapters.
	_ "github.com/runkora/kora/backend/internal/platform/integrations/atlassian"
	_ "github.com/runkora/kora/backend/internal/platform/integrations/github"
	_ "github.com/runkora/kora/backend/internal/platform/integrations/gitlab"
	_ "github.com/runkora/kora/backend/internal/platform/integrations/plane"
	_ "github.com/runkora/kora/backend/internal/platform/integrations/slack"
)

// SourceAdapter is the per-source plug-in that makes the inbound pipeline
// generic. The contract lives in the integrations package. The GitHub and
// Slack adapters come from their integration packages. The Alertmanager and
// generic adapters are adapter_alertmanager.go and adapter_generic.go.
type SourceAdapter = integrations.EventAdapter

// The optional interfaces of the contract, under the names this package uses.
type (
	senderIdentifier = integrations.SenderIdentifier
	chatAdapter      = integrations.ChatAdapter
	issuedSecret     = integrations.IssuedSecret
	handshaker       = integrations.Handshaker
	// SenderRole is a role a provider reports, with the text the console shows.
	SenderRole = integrations.SenderRole
	// Sender is who caused an event, as the provider reports it.
	Sender = integrations.Sender
)

// chatSchema is the catalog every chat adapter shares, so a chat trigger is
// written once for every platform.
//
//go:embed schemas/chat.json
var chatSchema []byte

// Source categories, read by the console in place of a provider list.
const (
	CategoryChat    = "chat"
	CategoryWebhook = "webhook"
)

// categoryOf reports whether an adapter's sources are chat or webhook sources.
func categoryOf(a SourceAdapter) string {
	if _, ok := a.(chatAdapter); ok {
		return CategoryChat
	}
	return CategoryWebhook
}

// sourceConfigured is implemented by adapters whose behavior comes from the
// source's config.
type sourceConfigured interface {
	// ValidateConfig refuses a config the adapter cannot run with.
	ValidateConfig(config map[string]any) error
	// ForSource returns the adapter for one source.
	ForSource(config map[string]any) (SourceAdapter, error)
}

// secretChecker is implemented by configured adapters whose method cannot use
// every secret, such as a Standard Webhooks source.
type secretChecker interface {
	// CheckSuppliedSecret refuses a supplied secret the method cannot use.
	CheckSuppliedSecret(secret string) error
}

// suppliedSecretChecker is implemented by configured adapters that accept a
// secret the admin supplies.
type suppliedSecretChecker interface {
	secretChecker
	// GenerateSecret returns a secret in the form the method expects, for a create that omits one.
	GenerateSecret() (string, error)
}

// Registry maps provider id → adapter and its catalog.
type Registry struct {
	adapters map[string]SourceAdapter
	catalogs map[string]*Catalog
	// integrationOnly holds the providers an Integration provides. Their
	// sources exist only as an Integration's projected TriggerSource.
	integrationOnly map[string]bool
}

// NewRegistry registers the adapter of every integration and this package's
// own adapters, and builds each catalog. A schema that does not build fails startup.
func NewRegistry() (*Registry, error) {
	r := &Registry{adapters: make(map[string]SourceAdapter), catalogs: make(map[string]*Catalog), integrationOnly: make(map[string]bool)}
	adapters := []SourceAdapter{&alertmanagerAdapter{}, &genericAdapter{}}
	for _, d := range integrations.All() {
		if d.Events != nil {
			adapters = append(adapters, d.Events.Adapter())
			r.integrationOnly[d.Events.TriggerProvider()] = true
		}
	}
	for _, a := range adapters {
		if err := r.register(a); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// IntegrationOnly reports whether a provider's sources exist only as part of an Integration.
func (r *Registry) IntegrationOnly(provider string) bool { return r.integrationOnly[provider] }

// standalone reports whether src is a source of such a provider that the API
// created. It takes no deliveries: only a projected source is part of an Integration.
func (r *Registry) standalone(src *WebhookSource) bool {
	return src.Source != declarative.SourceCRD && r.integrationOnly[src.Provider]
}

// register adds an adapter with its catalog. Chat adapters share the chat
// catalog, and a schema-less adapter gets an empty one, never nil.
func (r *Registry) register(a SourceAdapter) error {
	schema := a.Schema()
	if categoryOf(a) == CategoryChat {
		schema = chatSchema
	}
	c := &Catalog{events: map[string][]Field{}}
	if schema != nil {
		var err error
		if c, err = BuildCatalog(schema); err != nil {
			return fmt.Errorf("build %s catalog: %w", a.Provider(), err)
		}
	}
	r.adapters[a.Provider()] = a
	r.catalogs[a.Provider()] = c
	return nil
}

// Get returns the adapter for a provider, or (nil, false) if unregistered.
func (r *Registry) Get(provider string) (SourceAdapter, bool) {
	a, ok := r.adapters[provider]
	return a, ok
}

// ForSource returns the adapter a source runs with: the registered adapter, or
// its configured copy when the adapter reads the source's config.
func (r *Registry) ForSource(src WebhookSource) (SourceAdapter, error) {
	a, ok := r.adapters[src.Provider]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownProvider, src.Provider)
	}
	if c, ok := a.(sourceConfigured); ok {
		return c.ForSource(src.Config)
	}
	return a, nil
}

// Catalog returns a provider's catalog, or nil for an unknown provider.
func (r *Registry) Catalog(provider string) *Catalog {
	return r.catalogs[provider]
}

// Providers returns the registered provider ids (for validation/UI).
func (r *Registry) Providers() []string {
	out := make([]string, 0, len(r.adapters))
	for p := range r.adapters {
		out = append(out, p)
	}
	return out
}

// matchesCondition reports whether the delivery fields satisfy every clause of a
// trigger's match condition. Each clause is `field → allowed values`; a clause
// is satisfied when the field's value is one of the allowed values. An empty
// condition matches everything. A clause with an empty allowed-value list
// matches nothing: create and update reject one, so a stored one fails closed.
func matchesCondition(condition map[string][]string, fields map[string]string) bool {
	for key, allowed := range condition {
		if len(allowed) == 0 {
			return false
		}
		if !slices.Contains(allowed, fields[key]) {
			return false
		}
	}
	return true
}

// matchesContains reports whether every field in contains holds at least one of
// its substrings, ignoring case. A missing field is "" and contains nothing.
// An empty substring list matches nothing, as in matchesCondition.
func matchesContains(contains map[string][]string, fields map[string]string) bool {
	for key, subs := range contains {
		if len(subs) == 0 {
			return false
		}
		value := strings.ToLower(fields[key])
		if !slices.ContainsFunc(subs, func(sub string) bool { return strings.Contains(value, strings.ToLower(sub)) }) {
			return false
		}
	}
	return true
}

// validateProvider returns nil if the provider has a registered adapter.
func (r *Registry) validateProvider(provider string) error {
	if _, ok := r.Get(provider); !ok {
		return fmt.Errorf("%w: %q (known: %s)", ErrUnknownProvider, provider, strings.Join(r.Providers(), ", "))
	}
	return nil
}
