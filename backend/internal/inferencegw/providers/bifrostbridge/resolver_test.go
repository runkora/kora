package bifrostbridge

import (
	"reflect"
	"sync"
	"testing"

	"github.com/maximhq/bifrost/core/schemas"
)

// Not parallel: these tests install the process-wide resolver.

func TestResolver_Breakpoints(t *testing.T) {
	m := requestMap(t)
	tests := []struct {
		model string
		want  int
	}{
		{"us.zai.glm-5.3", 3},
		{"global.zai.glm-5.3", 3},
		{"zai.glm-5.3", 3},
		{"us." + noBreaker, 0},
		{"us.other.model", 0},
	}
	for _, tc := range tests {
		t.Run(tc.model, func(t *testing.T) {
			useLookup(t, testLookup)
			m["model"] = tc.model
			_, _, wire := convert(t, m, glmOptions)
			if got := countBreakpoints(wire); got != tc.want {
				t.Errorf("prompt_cache_breakpoint markers = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestResolver_NoResolverNoBreakpoints(t *testing.T) {
	schemas.SetCapabilityResolver(nil)
	_, _, wire := convert(t, requestMap(t), glmOptions)
	if got := countBreakpoints(wire); got != 0 {
		t.Errorf("markers = %d, want 0 without a resolver", got)
	}
}

// The resolver must set only one field: MaxOutputTokens would move bifrost's
// thinking-budget bands.
func TestResolver_SetsOnlyBreakpoint(t *testing.T) {
	useLookup(t, testLookup)
	caps := schemas.CapabilitiesFor(schemas.Bedrock, modelGLM)
	if caps == nil || caps.SupportsPromptCacheBreakpoint == nil || !*caps.SupportsPromptCacheBreakpoint {
		t.Fatalf("record for %s = %+v, want SupportsPromptCacheBreakpoint", modelGLM, caps)
	}
	if caps.MaxOutputTokens != nil {
		t.Errorf("MaxOutputTokens = %d, want unset", *caps.MaxOutputTokens)
	}
	blank := schemas.ModelCapabilities{SupportsPromptCacheBreakpoint: caps.SupportsPromptCacheBreakpoint}
	if !reflect.DeepEqual(*caps, blank) {
		t.Errorf("record sets more than one field: %+v", *caps)
	}
	if got := schemas.CapabilitiesFor(schemas.Bedrock, "us.other.model"); got != nil {
		t.Errorf("record for an unlisted model = %+v, want nil", got)
	}
}

func TestResolver_FalseEntry(t *testing.T) {
	useLookup(t, testLookup)
	caps := schemas.CapabilitiesFor(schemas.Bedrock, noBreaker)
	if caps == nil || caps.SupportsPromptCacheBreakpoint == nil || *caps.SupportsPromptCacheBreakpoint {
		t.Errorf("record = %+v, want an explicit false", caps)
	}
}

func TestResolver_IgnoresProvider(t *testing.T) {
	useLookup(t, testLookup)
	for _, provider := range []schemas.ModelProvider{schemas.Bedrock, schemas.OpenAI, schemas.Anthropic, schemas.BedrockMantle} {
		caps := schemas.CapabilitiesFor(provider, modelGLM)
		if caps == nil || caps.SupportsPromptCacheBreakpoint == nil || !*caps.SupportsPromptCacheBreakpoint {
			t.Errorf("provider %s: record = %+v", provider, caps)
		}
	}
}

func TestResolver_InstallOnce(t *testing.T) {
	installOnce = sync.Once{}
	t.Cleanup(func() {
		installOnce = sync.Once{}
		schemas.SetCapabilityResolver(nil)
	})
	first := func(string) (bool, bool) { return true, true }
	second := func(string) (bool, bool) { return false, false }

	InstallCapabilityResolver(first)
	InstallCapabilityResolver(second)

	if caps := schemas.CapabilitiesFor(schemas.Bedrock, "any.model"); caps == nil {
		t.Errorf("the second call replaced the first lookup")
	}
}

// Each test builds its own resolver with capabilityResolver, so none depends on
// the Once.
func TestResolver_TestsDoNotShareState(t *testing.T) {
	useLookup(t, func(string) (bool, bool) { return false, true })
	if caps := schemas.CapabilitiesFor(schemas.Bedrock, "x"); caps == nil || *caps.SupportsPromptCacheBreakpoint {
		t.Errorf("record = %+v", caps)
	}
	useLookup(t, testLookup)
	if caps := schemas.CapabilitiesFor(schemas.Bedrock, modelGLM); caps == nil || !*caps.SupportsPromptCacheBreakpoint {
		t.Errorf("record = %+v", caps)
	}
}
