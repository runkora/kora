package policy

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// ErrGrantRequirements marks an implied grant permission the caller lacks.
// Its name stays private because the caller may not see that vocabulary entry.
var ErrGrantRequirements = errors.New("a required permission exceeds your current access")

// ErrBundleVocabulary marks missing or invalid dependency data in the policy bundle.
var ErrBundleVocabulary = errors.New("invalid policy bundle vocabulary")

// ScopeRequirements indexes a vocabulary's direct requires edges for reuse
// across grants, roles and checks against the same bundle revision.
type ScopeRequirements struct {
	byScope map[string][]string
}

// GrantRequirements adds the gateway permission for registered MCP tools and
// prefixes. Keep it out of the upstream requires graph used by Rego: a person
// with only gateway access must never be able to delegate a tool through it.
func GrantRequirements(scope string, declared []string) []string {
	const gate = "mcp:invoke"
	if strings.HasPrefix(scope, "mcp:") && strings.HasSuffix(scope, ":use") && scope != "mcp:use" && !slices.Contains(declared, gate) {
		return append(slices.Clip(declared), gate)
	}
	return declared
}

// IndexRequirements includes each leaf's edges under its covering parents.
// Sorted leaves preserve the bundle's deterministic expansion order.
func IndexRequirements(edges map[string][]string) ScopeRequirements {
	index := make(map[string][]string, len(edges))
	for _, leaf := range slices.Sorted(maps.Keys(edges)) {
		for _, parent := range CoveringScopes(leaf) {
			index[parent] = append(index[parent], edges[leaf]...)
		}
	}
	return ScopeRequirements{byScope: index}
}

// Expand returns unique scopes followed by their transitive requirements.
// A scope enters the queue once, including when the vocabulary has cycles.
func (r ScopeRequirements) Expand(scopes []string) []string {
	seen := make(map[string]struct{}, len(scopes))
	out := make([]string, 0, len(scopes))
	add := func(scope string) {
		if _, ok := seen[scope]; !ok {
			seen[scope] = struct{}{}
			out = append(out, scope)
		}
	}
	for _, scope := range scopes {
		add(scope)
	}
	for i := 0; i < len(out); i++ {
		for _, dep := range r.byScope[out[i]] {
			add(dep)
		}
	}
	return out
}

// checkGrant checks only derived permissions. The caller validates explicit
// scopes separately and can report those names to the user.
func (r ScopeRequirements) checkGrant(held, explicit []string) error {
	if len(r.byScope) == 0 {
		return nil
	}
	covers := ScopeCoverage(held)
	for _, scope := range explicit {
		if !covers(scope) {
			// Let the issuer reject the explicit name without disclosing
			// whether the vocabulary declares any edges on it.
			return nil
		}
	}
	for _, scope := range r.Expand(explicit) {
		if !covers(scope) {
			return ErrGrantRequirements
		}
	}
	return nil
}

// bundleRequirements reads the vocabulary from an OPA bundle. Invalid or
// missing metadata must never silently turn off a grant check.
func bundleRequirements(data any) (ScopeRequirements, error) {
	doc, _ := data.(map[string]any)
	vocab, ok := doc["scope_vocabulary"].(map[string]any)
	if !ok {
		return ScopeRequirements{}, fmt.Errorf("%w: missing scope vocabulary", ErrBundleVocabulary)
	}
	edges := make(map[string][]string)
	for name, raw := range vocab {
		entry, ok := raw.(map[string]any)
		if !ok {
			return ScopeRequirements{}, fmt.Errorf("%w: invalid scope entry", ErrBundleVocabulary)
		}
		value, present := entry["requires"]
		deps, ok := value.([]any)
		if present && !ok {
			return ScopeRequirements{}, fmt.Errorf("%w: invalid scope requirements", ErrBundleVocabulary)
		}
		for _, v := range deps {
			dep, ok := v.(string)
			if !ok || dep == "" {
				return ScopeRequirements{}, fmt.Errorf("%w: invalid required scope", ErrBundleVocabulary)
			}
			edges[name] = append(edges[name], dep)
		}
		if required := GrantRequirements(name, edges[name]); len(required) > 0 {
			edges[name] = required
		}
	}
	return IndexRequirements(edges), nil
}
