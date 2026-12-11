package bifrostbridge

import (
	"sync"

	"github.com/maximhq/bifrost/core/schemas"
)

// Lookup reports whether model (wire name, any region prefix) is served by the
// bridge and whether it takes prompt_cache_breakpoint on input text.
type Lookup func(model string) (promptCacheBreakpoint, listed bool)

var installOnce sync.Once

// InstallCapabilityResolver installs the bifrost capability resolver once per
// process; later calls do nothing, so any start-up path may call it.
//
// The resolver ignores the provider and returns nil for unlisted models. For
// listed ones it sets only SupportsPromptCacheBreakpoint, never
// MaxOutputTokens: bifrost measures a thinking budget against it, so setting it
// would move the budget-to-effort bands.
func InstallCapabilityResolver(lookup Lookup) {
	installOnce.Do(func() {
		schemas.SetCapabilityResolver(capabilityResolver(lookup))
	})
}

func capabilityResolver(lookup Lookup) func(schemas.ModelProvider, string) *schemas.ModelCapabilities {
	return func(_ schemas.ModelProvider, model string) *schemas.ModelCapabilities {
		breakpoint, listed := lookup(model)
		if !listed {
			return nil
		}
		return &schemas.ModelCapabilities{SupportsPromptCacheBreakpoint: new(breakpoint)}
	}
}
