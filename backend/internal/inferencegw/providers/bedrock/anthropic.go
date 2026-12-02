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

// AnthropicMessages serves POST /v1/messages. Claude models take native SDK
// params and return a native *anthropic.Message with no translation, so nothing
// is lost.
// Bedrock always streams internally; we accumulate into a single Message.
//
// Models on the allow-list in messages_models.go go through the bifrost bridge
// to the OpenAI Responses API; any other model is refused with
// MODEL_NOT_SUPPORTED and must use POST /v1/chat/completions.
func (c *Connector) AnthropicMessages(ctx context.Context, params anthropic.MessageNewParams) (*anthropic.Message, error) {
	c.logger.Debug(ctx, "bedrock: AnthropicMessages start",
		logging.Field{Key: "model", Value: params.Model},
		logging.Field{Key: "max_tokens", Value: fmt.Sprintf("%d", params.MaxTokens)},
		logging.Field{Key: "msg_count", Value: fmt.Sprintf("%d", len(params.Messages))},
	)

	if c.dispatchBackend(params.Model) != backendAnthropic {
		return c.bridgeMessagesOrRefuse(ctx, params)
	}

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

// AnthropicMessagesStream is the streaming path for POST /v1/messages. For
// Claude models, events are forwarded raw from the Bedrock SSE stream so the
// handler can re-serialize them verbatim.
// Mid-stream errors are delivered as AnthropicStreamEvent{Err: ...} before the
// channel is closed. Non-Claude models behave as in AnthropicMessages.
func (c *Connector) AnthropicMessagesStream(ctx context.Context, params anthropic.MessageNewParams) (<-chan inferencegw.AnthropicStreamEvent, error) {
	c.logger.Debug(ctx, "bedrock: AnthropicMessagesStream start",
		logging.Field{Key: "model", Value: params.Model},
		logging.Field{Key: "max_tokens", Value: fmt.Sprintf("%d", params.MaxTokens)},
		logging.Field{Key: "msg_count", Value: fmt.Sprintf("%d", len(params.Messages))},
	)

	if c.dispatchBackend(params.Model) != backendAnthropic {
		return c.bridgeMessagesStreamOrRefuse(ctx, params)
	}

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
