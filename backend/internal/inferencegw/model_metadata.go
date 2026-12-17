package inferencegw

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// A combined window and the two independent per-direction ceilings have
// different meanings. Zero denotes absent evidence, never unlimited capacity.
type TokenLimits struct {
	Context int64 `json:"context_length,omitempty" yaml:"contextLength"`
	Input   int64 `json:"max_input_tokens,omitempty" yaml:"maxInputTokens"`
	Output  int64 `json:"max_output_tokens,omitempty" yaml:"maxOutputTokens"`
}

func (l TokenLimits) valid() bool {
	return l != (TokenLimits{}) && l.Input >= 0 && l.Output >= 0 && l.Context >= 0 &&
		(l.Context == 0 || (l.Input <= l.Context && l.Output <= l.Context))
}

func (l TokenLimits) intersect(other TokenLimits) TokenLimits {
	return TokenLimits{Context: min(l.Context, other.Context), Input: min(l.Input, other.Input), Output: min(l.Output, other.Output)}
}

// Restriction by an operator can fill an unknown ceiling or lower a known one.
func lower(a, b int64) int64 {
	if a == 0 || b == 0 {
		return max(a, b)
	}
	return min(a, b)
}

func (l TokenLimits) restrict(other TokenLimits) TokenLimits {
	r := TokenLimits{Context: lower(l.Context, other.Context), Input: lower(l.Input, other.Input), Output: lower(l.Output, other.Output)}
	if r.Context != 0 {
		r.Input = min(r.Context, r.Input)
		r.Output = min(r.Context, r.Output)
	}
	return r
}

type DeploymentLimit struct {
	Provider ProviderName `yaml:"provider"`
	ModelID  string       `yaml:"modelID"`
	Limits   TokenLimits  `yaml:"limits"`
}

// Report separate evidence so an operator can see why a limit was selected.
// Untrusted community estimates are never used for admission or billing.
type modelEvidence struct {
	Provider        TokenLimits       `json:"provider,omitzero"`
	Specification   TokenLimits       `json:"specification,omitzero"`
	Operator        TokenLimits       `json:"operator,omitzero"`
	ContextEstimate *contextEstimate  `json:"context_estimate,omitempty"`
	Advisory        *advisoryMetadata `json:"advisory,omitempty"`
}

func (e modelEvidence) limits() TokenLimits {
	return e.Provider.restrict(e.Specification).restrict(e.Operator)
}

type advisoryMetadata struct {
	Source    string    `json:"source"`
	FetchedAt time.Time `json:"fetched_at"`
	TokenLimits
	Tools         *bool `json:"tools,omitempty"`
	ParallelTools *bool `json:"parallel_tools,omitempty"`
	Reasoning     *bool `json:"reasoning,omitempty"`
	Schema        *bool `json:"response_schema,omitempty"`
	Caching       *bool `json:"prompt_caching,omitempty"`
}

type metadataSnapshot struct {
	at      time.Time
	entries map[string]advisoryMetadata
}

type contextEstimate struct {
	Source string `json:"source"`
	AsOf   string `json:"as_of"`
	Tokens int64  `json:"tokens"`
}

const (
	advisoryMaxAge = 72 * time.Hour
	contextMaxDays = 90
)

//go:embed modeldata/bedrock-context.json
var bedrockContextJSON []byte

type contextSnapshot struct {
	AsOf    string           `json:"as_of"`
	Context map[string]int64 `json:"context"`
	expires time.Time
}

type modelMetadata struct {
	contexts  contextSnapshot
	overrides map[pmKey]TokenLimits
	advisory  atomic.Pointer[metadataSnapshot]
}

// ConfigureMetadata runs before discovery or the pricing worker starts.
func (r *RoutingEngine) ConfigureMetadata(overrides []DeploymentLimit, source *LiteLLMPricingSource) error {
	var contexts contextSnapshot
	if err := json.Unmarshal(bedrockContextJSON, &contexts); err != nil {
		return fmt.Errorf("load context snapshot: %w", err)
	}
	asOf, err := time.Parse(time.DateOnly, contexts.AsOf)
	if err != nil {
		return fmt.Errorf("parse context snapshot date: %w", err)
	}
	contexts.expires = asOf.AddDate(0, 0, contextMaxDays)
	if source == nil {
		return fmt.Errorf("missing metadata source")
	}
	limits := make(map[pmKey]TokenLimits, len(overrides))
	for _, o := range overrides {
		k := pmKey{o.Provider, o.ModelID}
		if !o.Provider.Valid() || strings.TrimSpace(o.ModelID) == "" || !o.Limits.valid() {
			return fmt.Errorf("invalid model limits for %s/%s", o.Provider, o.ModelID)
		}
		if _, exists := limits[k]; exists {
			return fmt.Errorf("duplicate model limits for %s/%s", o.Provider, o.ModelID)
		}
		limits[k] = o.Limits
	}
	r.metadata.contexts = contexts
	r.metadata.overrides = limits
	source.metadata = &r.metadata
	return nil
}

// Parse separately from prices. A bad optional metadata field must never
// disqualify an otherwise valid price or change alias matching for billing.
func (m *modelMetadata) refresh(raw map[string]json.RawMessage, at time.Time) {
	snapshot := metadataSnapshot{at: at, entries: make(map[string]advisoryMetadata)}
	for id, b := range raw {
		var row struct {
			Provider  string `json:"litellm_provider"`
			Input     int64  `json:"max_input_tokens"`
			Output    int64  `json:"max_output_tokens"`
			Tools     *bool  `json:"supports_function_calling"`
			Parallel  *bool  `json:"supports_parallel_function_calling"`
			Reasoning *bool  `json:"supports_reasoning"`
			Schema    *bool  `json:"supports_response_schema"`
			Caching   *bool  `json:"supports_prompt_caching"`
		}
		if json.Unmarshal(b, &row) != nil {
			continue
		}
		provider, ok := resolveProvider(row.Provider)
		if !ok || provider != ProviderBedrock {
			continue
		}
		if strings.HasPrefix(id, "bedrock_mantle/") != (row.Provider == "bedrock_mantle") {
			continue
		}
		limits := TokenLimits{Input: row.Input, Output: row.Output}
		if !limits.valid() {
			continue
		}
		snapshot.entries[id] = advisoryMetadata{Source: "litellm", FetchedAt: at, TokenLimits: limits, Tools: row.Tools, ParallelTools: row.Parallel, Reasoning: row.Reasoning, Schema: row.Schema, Caching: row.Caching}
	}
	if len(snapshot.entries) > 0 {
		m.advisory.Store(&snapshot)
	}
}

func (m *modelMetadata) authoritative(pm *ProviderModel) modelEvidence {
	e := modelEvidence{Provider: pm.PublishedLimits, Specification: pm.DocumentedLimits, Operator: m.overrides[pmKey{pm.Provider, pm.ModelID}]}
	if !e.Provider.valid() {
		e.Provider = TokenLimits{}
	}
	return e
}

func (m *modelMetadata) evidence(pm *ProviderModel, at time.Time) modelEvidence {
	e := m.authoritative(pm)

	if pm.Provider.IsBedrockFamily() && at.Before(m.contexts.expires) {
		if window := m.contexts.Context[pm.ModelID]; window > 0 {
			e.ContextEstimate = &contextEstimate{Source: "models.dev", Tokens: window, AsOf: m.contexts.AsOf}
		}
	}
	s := m.advisory.Load()
	if !pm.Provider.IsBedrockFamily() || s == nil || at.Sub(s.at) > advisoryMaxAge {
		return e
	}
	for _, key := range pm.MetadataKeys {
		if a, ok := s.entries[key]; ok {
			e.Advisory = &a
			break
		}
	}
	return e
}

// documentedOutput is a deployment's authoritative output ceiling, or zero.
// The spending reservation never trusts advisory estimates.
func (r *RoutingEngine) documentedOutput(t RouteTarget) int64 {
	k := pmKey{t.Provider, t.ModelID}
	limits := r.metadata.overrides[k]
	if catalog := r.modelCatalog.Load(); catalog != nil {
		if i := slices.IndexFunc(*catalog, func(m ProviderModel) bool { return m.Provider == t.Provider && m.ModelID == t.ModelID }); i >= 0 {
			limits = r.metadata.authoritative(&(*catalog)[i]).limits()
		}
	}
	return limits.Output
}

func catalogRouteEnabled(route VirtualModelRoute, disabled map[string]bool, connectors map[ProviderName]ProviderConnector) bool {
	_, ok := connectors[route.Provider]
	return ok && route.Enabled && !disabled[string(route.Provider)+"/"+route.ModelID]
}

func (m *modelMetadata) commonLimits(vm VirtualModel, idx map[pmKey]*ProviderModel, disabled map[string]bool, connectors map[ProviderName]ProviderConnector) TokenLimits {
	var result TokenLimits
	first := true
	for _, route := range vm.Routes {
		if !catalogRouteEnabled(route, disabled, connectors) {
			continue
		}
		k := pmKey{route.Provider, route.ModelID}
		l := m.overrides[k]
		// The price index also contains aliases. Do not let an ambiguous alias
		// inherit a capability from whichever model happened to be listed first.
		if pm := idx[k]; pm != nil && pm.ModelID == route.ModelID {
			l = m.authoritative(pm).limits()
		}
		if first {
			result = l
			first = false
		} else {
			result = result.intersect(l)
		}
	}
	return result
}

// Some OpenAI-compatible listings publish limits beyond the SDK's model
// schema. Never interpret an unqualified max_tokens as a context window.
func ListedLimits(raw string) TokenLimits {
	var row struct {
		TokenLimits
		Top struct {
			Context int64 `json:"context_length"`
		} `json:"top_provider"`
	}
	if json.Unmarshal([]byte(raw), &row) != nil {
		return TokenLimits{}
	}
	// An aggregator's top provider is only a single possible deployment.
	// Use the model-level window unless the top provider gives a smaller one.
	if row.Top.Context > 0 && row.Context > row.Top.Context {
		row.TokenLimits = row.restrict(TokenLimits{Context: row.Top.Context})
	}
	return row.TokenLimits
}
