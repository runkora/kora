package bedrock

import (
	"context"
	"errors"
	"fmt"
	"io"

	anthropic "github.com/anthropics/anthropic-sdk-go"

	"github.com/runkora/kora/backend/internal/inferencegw"
	"github.com/runkora/kora/backend/internal/inferencegw/providers/convert"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// AnthropicMessages is the zero-translation path for POST /v1/messages.
// It takes native SDK params directly (decoded by the handler from the wire)
// and returns a native *anthropic.Message, so no information is lost.
// Bedrock always streams internally; we accumulate into a single Message.
//
// Only Anthropic/Claude models are supported on this endpoint. Non-Anthropic
// models must use POST /v1/chat/completions via the OpenAI dialect.
func (c *Connector) AnthropicMessages(ctx context.Context, params anthropic.MessageNewParams) (*anthropic.Message, error) {
	c.logger.Debug(ctx, "bedrock: AnthropicMessages start",
		logging.Field{Key: "model", Value: params.Model},
		logging.Field{Key: "max_tokens", Value: fmt.Sprintf("%d", params.MaxTokens)},
		logging.Field{Key: "msg_count", Value: fmt.Sprintf("%d", len(params.Messages))},
	)

	if c.dispatchBackend(params.Model) != backendAnthropic {
		return nil, &inferencegw.ConnectorError{
			Provider:  inferencegw.ProviderBedrock,
			Code:      "MODEL_NOT_SUPPORTED",
			Retryable: false,
			Underlying: fmt.Errorf(
				"model %q is not supported on the Anthropic Messages API endpoint; "+
					"only Anthropic/Claude models are supported — use POST /v1/chat/completions for this model",
				params.Model,
			),
		}
	}

	params = bedrockThinkingDisplay(params)
	accumulated, eventCount, err := convert.AccumulateAnthropicStream(ctx, c.anthropicClient.Messages.NewStreaming(ctx, params), inferencegw.ProviderBedrock)
	if err != nil {
		c.logger.Error(ctx, "bedrock: AnthropicMessages stream error",
			logging.Field{Key: "error", Value: err.Error()},
			logging.Field{Key: "events_before_error", Value: fmt.Sprintf("%d", eventCount)},
		)
		return nil, err
	}

	c.logger.Debug(ctx, "bedrock: AnthropicMessages done",
		logging.Field{Key: "event_count", Value: fmt.Sprintf("%d", eventCount)},
		logging.Field{Key: "stop_reason", Value: string(accumulated.StopReason)},
	)
	return accumulated, nil
}

// AnthropicMessagesStream is the zero-translation streaming path for POST /v1/messages.
// Events are forwarded raw from the Bedrock SSE stream so the handler can
// re-serialize them verbatim to the client without any intermediate conversion.
// Mid-stream errors are delivered as AnthropicStreamEvent{Err: ...} before the
// channel is closed.
//
// Only Anthropic/Claude models are supported on this endpoint. Non-Anthropic
// models must use POST /v1/chat/completions via the OpenAI dialect.
func (c *Connector) AnthropicMessagesStream(ctx context.Context, params anthropic.MessageNewParams) (<-chan inferencegw.AnthropicStreamEvent, error) {
	c.logger.Debug(ctx, "bedrock: AnthropicMessagesStream start",
		logging.Field{Key: "model", Value: params.Model},
		logging.Field{Key: "max_tokens", Value: fmt.Sprintf("%d", params.MaxTokens)},
		logging.Field{Key: "msg_count", Value: fmt.Sprintf("%d", len(params.Messages))},
	)

	if c.dispatchBackend(params.Model) != backendAnthropic {
		return nil, &inferencegw.ConnectorError{
			Provider:  inferencegw.ProviderBedrock,
			Code:      "MODEL_NOT_SUPPORTED",
			Retryable: false,
			Underlying: fmt.Errorf(
				"model %q is not supported on the Anthropic Messages API endpoint; "+
					"only Anthropic/Claude models are supported — use POST /v1/chat/completions for this model",
				params.Model,
			),
		}
	}

	params = bedrockThinkingDisplay(params)
	stream := c.anthropicClient.Messages.NewStreaming(ctx, params)

	ch := make(chan inferencegw.AnthropicStreamEvent, 32)
	go func() {
		defer close(ch)
		defer stream.Close()
		var eventCount int
		for stream.Next() {
			eventCount++
			ch <- inferencegw.AnthropicStreamEvent{Event: stream.Current()}
		}
		if err := stream.Err(); err != nil && !errors.Is(err, io.EOF) {
			c.logger.Error(ctx, "bedrock: AnthropicMessagesStream stream error",
				logging.Field{Key: "error", Value: err.Error()},
				logging.Field{Key: "events_before_error", Value: fmt.Sprintf("%d", eventCount)},
			)
			ch <- inferencegw.AnthropicStreamEvent{Err: convert.MapAnthropicError(inferencegw.ProviderBedrock, err)}
			return
		}
		c.logger.Debug(ctx, "bedrock: AnthropicMessagesStream done",
			logging.Field{Key: "event_count", Value: fmt.Sprintf("%d", eventCount)},
		)
	}()

	return ch, nil
}

// bedrockThinkingDisplay rewrites a thinking display that Bedrock does not
// accept to "summarized", for both adaptive and enabled thinking. Bedrock
// accepts only "summarized" and "omitted" and answers anything else with a
// 400. Claude Code sends "updates", the value the Anthropic API added with the
// thinking-display-updates-2026-08-18 beta, so without this every Claude Code
// request with thinking fails on Bedrock. "summarized" is the closest value
// Bedrock has: thinking still comes back, as summaries.
//
// The thinking config is copied before the change. params arrives by value,
// but Thinking.OfAdaptive and Thinking.OfEnabled are pointers the caller
// shares, and a request that fails over to Bedrock must reach any later target
// exactly as the client sent it.
func bedrockThinkingDisplay(params anthropic.MessageNewParams) anthropic.MessageNewParams {
	if adaptive := params.Thinking.OfAdaptive; adaptive != nil && !bedrockDisplay(string(adaptive.Display)) {
		rewritten := *adaptive
		rewritten.Display = anthropic.ThinkingConfigAdaptiveDisplaySummarized
		params.Thinking.OfAdaptive = &rewritten
	}
	if enabled := params.Thinking.OfEnabled; enabled != nil && !bedrockDisplay(string(enabled.Display)) {
		rewritten := *enabled
		rewritten.Display = anthropic.ThinkingConfigEnabledDisplaySummarized
		params.Thinking.OfEnabled = &rewritten
	}
	return params
}

// bedrockDisplay reports whether Bedrock accepts a thinking display value. An
// empty value means the field is absent and is left to Bedrock's default.
func bedrockDisplay(display string) bool {
	switch display {
	case "", "summarized", "omitted":
		return true
	}
	return false
}
