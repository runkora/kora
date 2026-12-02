package bedrock

import (
	"slices"
	"testing"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/runkora/kora/backend/internal/inferencegw"
)

func TestMessagesModelFor(t *testing.T) {
	t.Parallel()
	listed := []string{
		"us.zai.glm-5.3", "global.zai.glm-5.3", "eu.zai.glm-5.3", "zai.glm-5.3",
		"global.moonshotai.kimi-k3.1", "us.moonshotai.kimi-k3.1", "moonshotai.kimi-k3.1",
	}
	for _, id := range listed {
		if _, ok := messagesModelFor(id); !ok {
			t.Errorf("%s is not on the allow-list", id)
		}
	}
	unlisted := []string{
		"us.zai.glm-5", "zai.glm-4.7-flash", "moonshotai.kimi-k3", "anthropic.claude-sonnet-4-5",
		"openai.gpt-oss-120b", "amazon.titan-embed-text-v2:0", "zai.glm-5.3-extra", "",
	}
	for _, id := range unlisted {
		if _, ok := messagesModelFor(id); ok {
			t.Errorf("%s is on the allow-list", id)
		}
	}
}

// The entries record facts about each model. A change here is a decision.
func TestMessagesModels_Entries(t *testing.T) {
	t.Parallel()
	want := map[string]messagesModel{
		"zai.glm-5.3": {
			API: apiResponses, MaxOutputTokens: 131072, DefaultEffort: "high", MaxToolNameLen: 64,
			PromptCacheKey: false, PromptCacheBreakpoint: true, KeepThinking: true,
		},
		"moonshotai.kimi-k3.1": {
			API: apiResponses, MaxOutputTokens: 0, DefaultEffort: "high", MaxToolNameLen: 0, ToolResultImages: true,
			PromptCacheKey: false, PromptCacheBreakpoint: true, KeepThinking: true,
		},
	}
	if len(messagesModels) != len(want) {
		t.Errorf("allow-list has %d entries, want %d", len(messagesModels), len(want))
	}
	for id, entry := range want {
		if got := messagesModels[id]; got != entry {
			t.Errorf("%s = %+v\nwant %+v", id, got, entry)
		}
	}
	for id, entry := range messagesModels {
		if entry.ReplayThinking || entry.ExplicitCache {
			t.Errorf("%s has a test switch on: %+v", id, entry)
		}
	}
}

func TestMessagesModel_RequestOptions(t *testing.T) {
	t.Parallel()
	m := messagesModels["zai.glm-5.3"]
	opt := m.requestOptions("key")
	if opt.MaxOutputTokens != 131072 || opt.DefaultEffort != "high" || opt.MaxToolNameLen != 64 || opt.CacheKey != "key" ||
		!opt.KeepThinking || opt.ToolResultImages || opt.ReplayThinking || opt.ExplicitCache {
		t.Errorf("options = %+v", opt)
	}
}

func TestComputeDialects_MessagesBridge(t *testing.T) {
	t.Parallel()
	text := []inferencegw.Modality{inferencegw.ModalityText}
	both := []inferencegw.APIDialect{inferencegw.DialectOpenAI, inferencegw.DialectAnthropic}
	openaiOnly := []inferencegw.APIDialect{inferencegw.DialectOpenAI}
	tests := []struct {
		id   string
		mods []inferencegw.Modality
		want []inferencegw.APIDialect
	}{
		{"us.zai.glm-5.3", text, both},
		{"global.moonshotai.kimi-k3.1", text, both},
		{"us.anthropic.claude-sonnet-4-5-20250929-v1:0", text, both},
		{"us.zai.glm-5", text, openaiOnly},
		{"openai.gpt-oss-120b", text, openaiOnly},
		{"us.zai.glm-5.3", []inferencegw.Modality{inferencegw.ModalityEmbedding}, nil},
	}
	for _, tc := range tests {
		if got := computeDialects(tc.id, tc.mods); !slices.Equal(got, tc.want) {
			t.Errorf("computeDialects(%s) = %v, want %v", tc.id, got, tc.want)
		}
	}
}

// The resolver lists only allow-list models, sets only the breakpoint flag and
// ignores the provider.
func TestInstallBridgeResolver(t *testing.T) {
	t.Parallel()
	installBridgeResolver()
	installBridgeResolver()
	for _, id := range []string{"us.zai.glm-5.3", "global.zai.glm-5.3", "global.moonshotai.kimi-k3.1"} {
		caps := schemas.CapabilitiesFor(schemas.Bedrock, id)
		if caps == nil || caps.SupportsPromptCacheBreakpoint == nil || !*caps.SupportsPromptCacheBreakpoint {
			t.Errorf("%s: record = %+v, want SupportsPromptCacheBreakpoint", id, caps)
			continue
		}
		if caps.MaxOutputTokens != nil {
			t.Errorf("%s: the record sets MaxOutputTokens, which moves the effort bands", id)
		}
	}
	if caps := schemas.CapabilitiesFor(schemas.Bedrock, "us.zai.glm-5"); caps != nil {
		t.Errorf("record for an unlisted model = %+v", caps)
	}
}
