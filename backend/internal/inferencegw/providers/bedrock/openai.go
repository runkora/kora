package bedrock

import (
	"context"

	"fmt"
	"time"

	openai "github.com/openai/openai-go/v3"

	"github.com/runkora/kora/backend/internal/inferencegw"
	"github.com/runkora/kora/backend/internal/inferencegw/providers/bridge"
	"github.com/runkora/kora/backend/internal/inferencegw/providers/convert"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// ChatCompletion sends a non-streaming request via the appropriate Bedrock endpoint.
//
// Selected Nova and Mistral models use Converse. Claude uses Messages.
// Responses-only deployments use the Chat bridge. Other models use native Chat.
func (c *Connector) ChatCompletion(ctx context.Context, params openai.ChatCompletionNewParams) (*inferencegw.OpenAIResult, error) {
	if usesConverse(params.Model) {
		return c.converse(ctx, params)
	}
	switch c.dispatchBackend(params.Model) {
	case backendAnthropic, backendMantleMessages:
		return c.claudeChatCompletion(ctx, params)
	case backendMantle:
		return wrapCompletion(c.mantleChatCompletion(ctx, params))
	case backendMantleOpenAIV1:
		return bridge.ChatViaResponses(ctx, c, params)
	default:
		return wrapCompletion(c.openaiChatCompletion(ctx, params))
	}
}

// wrapCompletion adapts a provider that speaks OpenAI natively, and so never
// reports a cache-write bucket of its own.
func wrapCompletion(resp *openai.ChatCompletion, err error) (*inferencegw.OpenAIResult, error) {
	if err != nil {
		return nil, err
	}
	return &inferencegw.OpenAIResult{Completion: resp}, nil
}

// ChatCompletionStream opens a streaming request via the appropriate Bedrock endpoint.
func (c *Connector) ChatCompletionStream(ctx context.Context, params openai.ChatCompletionNewParams) (<-chan inferencegw.OpenAIStreamResult, error) {
	if usesConverse(params.Model) {
		return c.converseStream(ctx, params)
	}
	switch c.dispatchBackend(params.Model) {
	case backendAnthropic, backendMantleMessages:
		return c.claudeChatCompletionStream(ctx, params)
	case backendMantle:
		return c.mantleChatCompletionStream(ctx, params)
	case backendMantleOpenAIV1:
		return bridge.ChatStreamViaResponses(ctx, c, params)
	default:
		return c.openaiChatCompletionStream(ctx, params)
	}
}

// openaiChatCompletion calls the Bedrock OpenAI-compatible endpoint.
// Used for non-Anthropic models (Titan, Nova, Llama, Mistral, etc.).
func (c *Connector) openaiChatCompletion(ctx context.Context, params openai.ChatCompletionNewParams) (*openai.ChatCompletion, error) {
	c.logger.Debug(ctx, "bedrock: openaiChatCompletion start",
		logging.Field{Key: "model", Value: params.Model},
		logging.Field{Key: "msg_count", Value: fmt.Sprintf("%d", len(params.Messages))},
	)

	resp, err := c.openaiClient.Chat.Completions.New(ctx, params)
	if err != nil {
		c.logger.Error(ctx, "bedrock: openaiChatCompletion error",
			logging.Field{Key: "error", Value: err.Error()},
		)
		return nil, convert.MapOpenAIError(inferencegw.ProviderBedrock, err)
	}

	if len(resp.Choices) > 0 {
		c.logger.Debug(ctx, "bedrock: openaiChatCompletion done",
			logging.Field{Key: "finish_reason", Value: resp.Choices[0].FinishReason},
		)
	}
	return resp, nil
}

// openaiChatCompletionStream streams from the Bedrock OpenAI-compatible endpoint.
// Used for non-Anthropic models (Titan, Nova, Llama, Mistral, etc.).
func (c *Connector) openaiChatCompletionStream(ctx context.Context, params openai.ChatCompletionNewParams) (<-chan inferencegw.OpenAIStreamResult, error) {
	c.logger.Debug(ctx, "bedrock: openaiChatCompletionStream start",
		logging.Field{Key: "model", Value: params.Model},
		logging.Field{Key: "msg_count", Value: fmt.Sprintf("%d", len(params.Messages))},
	)

	stream := c.openaiClient.Chat.Completions.NewStreaming(ctx, params)

	ch := make(chan inferencegw.OpenAIStreamResult, 32)
	go func() {
		defer close(ch)
		defer stream.Close()
		chunkCount := 0
		for stream.Next() {
			chunkCount++
			cur := stream.Current()
			ch <- inferencegw.OpenAIStreamResult{Chunk: &cur}
		}
		if err := stream.Err(); err != nil {
			c.logger.Error(ctx, "bedrock: openaiChatCompletionStream error",
				logging.Field{Key: "error", Value: err.Error()},
				logging.Field{Key: "chunks_before_error", Value: fmt.Sprintf("%d", chunkCount)},
			)
			ch <- inferencegw.OpenAIStreamResult{Err: convert.MapOpenAIError(inferencegw.ProviderBedrock, err)}
			return
		}
		c.logger.Debug(ctx, "bedrock: openaiChatCompletionStream done",
			logging.Field{Key: "chunk_count", Value: fmt.Sprintf("%d", chunkCount)},
		)
	}()

	return ch, nil
}

// claudeChatCompletion routes a Claude/Anthropic model request through the Bedrock
// Anthropic Messages API and converts the response back to an openai.ChatCompletion
// SDK type. This is a Bedrock topology constraint — Anthropic models are not
// available on the OpenAI-compatible Bedrock endpoint.
func (c *Connector) claudeChatCompletion(ctx context.Context, params openai.ChatCompletionNewParams) (*inferencegw.OpenAIResult, error) {
	if err := convert.CheckChat(ctx, c.Name(), &params, false); err != nil {
		return nil, err
	}
	anthropicParams, err := convert.OpenAIParamsToAnthropicParams(params)
	if err != nil {
		return nil, convert.WrapTranslationError(c.Name(), err)
	}
	c.logger.Debug(ctx, "bedrock: claudeChatCompletion start",
		logging.Field{Key: "model", Value: anthropicParams.Model},
		logging.Field{Key: "max_tokens", Value: fmt.Sprintf("%d", anthropicParams.MaxTokens)},
		logging.Field{Key: "msg_count", Value: fmt.Sprintf("%d", len(anthropicParams.Messages))},
	)

	startedAt := time.Now().Unix()
	// Stream and accumulate: a synchronous invoke is rejected when max_tokens
	// implies a call longer than 10 minutes.
	msg, eventCount, err := convert.AccumulateAnthropicStream(ctx, func() convert.AnthropicStream {
		return c.messageService(params.Model).NewStreaming(ctx, anthropicParams)
	}, inferencegw.ProviderBedrock)
	if err != nil {
		c.logger.Error(ctx, "bedrock: claudeChatCompletion error",
			logging.Field{Key: "error", Value: err.Error()},
			logging.Field{Key: "events_before_error", Value: fmt.Sprintf("%d", eventCount)},
		)
		return nil, err
	}

	c.logger.Debug(ctx, "bedrock: claudeChatCompletion done",
		logging.Field{Key: "stop_reason", Value: string(msg.StopReason)},
	)
	return &inferencegw.OpenAIResult{
		Completion:          convert.AnthropicMessageToOpenAI(msg, startedAt),
		CacheCreationTokens: msg.Usage.CacheCreationInputTokens,
	}, nil
}

// claudeChatCompletionStream routes a Claude/Anthropic model streaming request through
// the Bedrock Anthropic Messages API and converts events to OpenAI chat.completion.chunk
// objects.
func (c *Connector) claudeChatCompletionStream(ctx context.Context, params openai.ChatCompletionNewParams) (<-chan inferencegw.OpenAIStreamResult, error) {
	if err := convert.CheckChat(ctx, c.Name(), &params, false); err != nil {
		return nil, err
	}
	anthropicParams, err := convert.OpenAIParamsToAnthropicParams(params)
	if err != nil {
		return nil, convert.WrapTranslationError(c.Name(), err)
	}
	c.logger.Debug(ctx, "bedrock: claudeChatCompletionStream start",
		logging.Field{Key: "model", Value: anthropicParams.Model},
		logging.Field{Key: "max_tokens", Value: fmt.Sprintf("%d", anthropicParams.MaxTokens)},
		logging.Field{Key: "msg_count", Value: fmt.Sprintf("%d", len(anthropicParams.Messages))},
	)

	stream := c.messageService(params.Model).NewStreaming(ctx, anthropicParams)
	return convert.AnthropicStreamToOpenAIChunks(stream, inferencegw.ProviderBedrock, func(events int, err error) {
		if err != nil {
			c.logger.Error(ctx, "bedrock: claudeChatCompletionStream error",
				logging.Field{Key: "error", Value: err.Error()},
				logging.Field{Key: "events_before_error", Value: fmt.Sprintf("%d", events)},
			)
			return
		}
		c.logger.Debug(ctx, "bedrock: claudeChatCompletionStream done",
			logging.Field{Key: "event_count", Value: fmt.Sprintf("%d", events)},
		)
	}), nil
}

// mantleChatCompletion calls the Bedrock Mantle endpoint for OpenAI models.
func (c *Connector) mantleChatCompletion(ctx context.Context, params openai.ChatCompletionNewParams) (*openai.ChatCompletion, error) {
	c.logger.Debug(ctx, "bedrock: mantleChatCompletion start",
		logging.Field{Key: "model", Value: params.Model},
		logging.Field{Key: "msg_count", Value: fmt.Sprintf("%d", len(params.Messages))},
	)

	params.Model = mantleModelID(params.Model)
	resp, err := c.mantleClient.Chat.Completions.New(ctx, params)
	if err != nil {
		c.logger.Error(ctx, "bedrock: mantleChatCompletion error",
			logging.Field{Key: "error", Value: err.Error()},
		)
		return nil, convert.MapOpenAIError(inferencegw.ProviderBedrock, err)
	}

	if len(resp.Choices) > 0 {
		c.logger.Debug(ctx, "bedrock: mantleChatCompletion done",
			logging.Field{Key: "finish_reason", Value: resp.Choices[0].FinishReason},
		)
	}
	return resp, nil
}

// mantleChatCompletionStream streams from the Bedrock Mantle endpoint for OpenAI models.
func (c *Connector) mantleChatCompletionStream(ctx context.Context, params openai.ChatCompletionNewParams) (<-chan inferencegw.OpenAIStreamResult, error) {
	c.logger.Debug(ctx, "bedrock: mantleChatCompletionStream start",
		logging.Field{Key: "model", Value: params.Model},
		logging.Field{Key: "msg_count", Value: fmt.Sprintf("%d", len(params.Messages))},
	)

	params.Model = mantleModelID(params.Model)
	stream := c.mantleClient.Chat.Completions.NewStreaming(ctx, params)

	ch := make(chan inferencegw.OpenAIStreamResult, 32)
	go func() {
		defer close(ch)
		defer stream.Close()
		chunkCount := 0
		for stream.Next() {
			chunkCount++
			cur := stream.Current()
			ch <- inferencegw.OpenAIStreamResult{Chunk: &cur}
		}
		if err := stream.Err(); err != nil {
			c.logger.Error(ctx, "bedrock: mantleChatCompletionStream error",
				logging.Field{Key: "error", Value: err.Error()},
				logging.Field{Key: "chunks_before_error", Value: fmt.Sprintf("%d", chunkCount)},
			)
			ch <- inferencegw.OpenAIStreamResult{Err: convert.MapOpenAIError(inferencegw.ProviderBedrock, err)}
			return
		}
		c.logger.Debug(ctx, "bedrock: mantleChatCompletionStream done",
			logging.Field{Key: "chunk_count", Value: fmt.Sprintf("%d", chunkCount)},
		)
	}()

	return ch, nil
}
