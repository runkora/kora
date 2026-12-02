package bedrock

import "github.com/runkora/kora/backend/internal/inferencegw/providers/bifrostbridge"

type upstreamAPI string

// apiResponses is POST /openai/v1/responses on bedrock-runtime.
const apiResponses upstreamAPI = "responses"

// defaultReasoningEffort is "high": without an effort the models reason at "max".
const defaultReasoningEffort = "high"

// messagesModel is one allow-list entry for a non-Claude model that
// POST /v1/messages serves through the bifrost bridge. Each field records a
// fact checked live against the model.
type messagesModel struct {
	// API has no fallback to another API.
	API upstreamAPI
	// MaxOutputTokens zero means no cap.
	MaxOutputTokens int
	DefaultEffort   string
	// MaxToolNameLen zero means the model takes Claude Code's tool names, so no aliasing.
	MaxToolNameLen   int
	ToolResultImages bool
	// PromptCacheKey sends a derived prompt_cache_key when the request has a run id.
	// Off until an A/B test shows a cache gain; turn it on only for that test.
	PromptCacheKey        bool
	PromptCacheBreakpoint bool
	KeepThinking          bool
	// ReplayThinking is off, a test switch.
	ReplayThinking bool
	// ExplicitCache is off, a test switch.
	ExplicitCache bool
}

// messagesModels is keyed by the model id without its region prefix.
var messagesModels = map[string]messagesModel{
	// GLM 5.3 is text only per its AWS model card. The 64-character tool name
	// limit is not verified live.
	"zai.glm-5.3": {
		API:                   apiResponses,
		MaxOutputTokens:       131072,
		DefaultEffort:         defaultReasoningEffort,
		MaxToolNameLen:        64,
		PromptCacheKey:        false,
		PromptCacheBreakpoint: true,
		KeepThinking:          true,
	},
	// Kimi K3.1 takes images, including inside tool results, and tool names of
	// 128 characters (verified live with 65 and 128). The AWS model card gives no
	// maximum for output tokens, so MaxOutputTokens stays zero and nothing caps it.
	"moonshotai.kimi-k3.1": {
		API:                   apiResponses,
		DefaultEffort:         defaultReasoningEffort,
		ToolResultImages:      true,
		PromptCacheKey:        false,
		PromptCacheBreakpoint: true,
		KeepThinking:          true,
	},
}

func messagesModelFor(modelID string) (messagesModel, bool) {
	m, ok := messagesModels[stripRegionPrefix(modelID)]
	return m, ok
}

func isMessagesBridgeModel(modelID string) bool {
	_, ok := messagesModelFor(modelID)
	return ok
}

// requestOptions maps the entry to bridge settings; an empty cacheKey sends none.
func (m messagesModel) requestOptions(cacheKey string) bifrostbridge.RequestOptions {
	return bifrostbridge.RequestOptions{
		MaxOutputTokens:  m.MaxOutputTokens,
		DefaultEffort:    m.DefaultEffort,
		MaxToolNameLen:   m.MaxToolNameLen,
		ToolResultImages: m.ToolResultImages,
		CacheKey:         cacheKey,
		KeepThinking:     m.KeepThinking,
		ReplayThinking:   m.ReplayThinking,
		ExplicitCache:    m.ExplicitCache,
	}
}

// installBridgeResolver installs the bifrost resolver built from the allow-list;
// it is idempotent.
func installBridgeResolver() {
	bifrostbridge.InstallCapabilityResolver(func(model string) (promptCacheBreakpoint, listed bool) {
		m, ok := messagesModelFor(model)
		return m.PromptCacheBreakpoint, ok
	})
}
