// Package bifrostbridge converts Anthropic Messages requests to OpenAI
// Responses requests and Responses stream events back, via bifrost. It is the
// only package that imports bifrost and owns its process-wide capability
// resolver (see InstallCapabilityResolver).
package bifrostbridge

const (
	keyType       = "type"
	keyText       = "text"
	keyName       = "name"
	keyContent    = "content"
	keyRole       = "role"
	keyTools      = "tools"
	keyToolChoice = "tool_choice"
	keyMessages   = "messages"
	keyThinking   = "thinking"
	keyIsError    = "is_error"

	blockText       = "text"
	blockImage      = "image"
	blockThinking   = "thinking"
	blockToolUse    = "tool_use"
	blockToolResult = "tool_result"

	roleAssistant  = "assistant"
	toolChoiceTool = "tool"
	toolTypeCustom = "custom"
)

const (
	effortNone    = "none"
	effortMinimal = "minimal"
	effortLow     = "low"
	effortHigh    = "high"

	cacheModeExplicit = "explicit"
	errorPrefix       = "Error:"
	imageNotice       = "[image returned by the tool is not shown: the model is text only]"
)

// RequestOptions holds the per-model settings of one conversion. The zero
// value converts with every optional rule off.
type RequestOptions struct {
	// MaxOutputTokens caps max_output_tokens. Zero means no cap.
	MaxOutputTokens int
	// DefaultEffort is the effort for a request that sets none. Empty means "high".
	DefaultEffort string
	// MaxToolNameLen: a longer name, or one outside [a-zA-Z0-9_-], gets an
	// alias on the wire. Zero turns aliasing off.
	MaxToolNameLen int
	// ToolResultImages false replaces images in tool results with a text notice.
	ToolResultImages bool
	// CacheKey is sent as prompt_cache_key. Empty sends none.
	CacheKey string
	// KeepThinking false drops thinking and redacted_thinking blocks from the response.
	KeepThinking bool
	// ReplayThinking sends earlier thinking blocks back as reasoning items.
	ReplayThinking bool
	// ExplicitCache sends prompt_cache_options mode "explicit"; it exists to
	// measure explicit caching.
	ExplicitCache bool
}
