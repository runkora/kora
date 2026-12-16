package vertexai

import (
	"context"

	"github.com/openai/openai-go/v3/responses"

	"github.com/runkora/kora/backend/internal/inferencegw"
	"github.com/runkora/kora/backend/internal/inferencegw/providers/bridge"
)

// Responses translates to Claude Messages or Vertex Chat Completions.
func (c *Connector) Responses(ctx context.Context, params responses.ResponseNewParams) (*inferencegw.ResponsesResult, error) {
	if isClaudeModel(params.Model) {
		return bridge.NewAnthropicResponsesBridge(&c.anthropicClient.Messages, c.name, c.logger).Execute(ctx, params)
	}

	return bridge.ResponsesViaChat(ctx, c, params)
}

// ResponsesStream follows the same model-specific route as Responses.
func (c *Connector) ResponsesStream(ctx context.Context, params responses.ResponseNewParams) (<-chan inferencegw.ResponsesStreamResult, error) {
	if isClaudeModel(params.Model) {
		return bridge.NewAnthropicResponsesBridge(&c.anthropicClient.Messages, c.name, c.logger).ExecuteStream(ctx, params)
	}

	return bridge.ResponsesStreamViaChat(ctx, c, params)
}
