package bedrock

import (
	"context"
	"errors"
	"fmt"
	"io"

	anthropic "github.com/anthropics/anthropic-sdk-go"

	"github.com/runkora/kora/backend/internal/inferencegw"
	"github.com/runkora/kora/backend/internal/inferencegw/providers/bridge"
	"github.com/runkora/kora/backend/internal/inferencegw/providers/convert"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// AnthropicMessages is the zero-translation path for POST /v1/messages.
// It takes native SDK params directly (decoded by the handler from the wire)
// and returns a native *anthropic.Message, so no information is lost.
// Bedrock always streams internally; we accumulate into a single Message.
//
// Other text models use the appropriate native upstream API.
func (c *Connector) AnthropicMessages(ctx context.Context, params anthropic.MessageNewParams) (*anthropic.Message, error) {
	c.logger.Debug(ctx, "bedrock: AnthropicMessages start",
		logging.Field{Key: "model", Value: params.Model},
		logging.Field{Key: "max_tokens", Value: fmt.Sprintf("%d", params.MaxTokens)},
		logging.Field{Key: "msg_count", Value: fmt.Sprintf("%d", len(params.Messages))},
	)

	if c.dispatchBackend(params.Model) == backendMantleOpenAIV1 {
		return bridge.MessagesViaResponses(ctx, c, params)
	}
	if !isAnthropicModel(params.Model) {
		return bridge.MessagesViaChat(ctx, c, params)
	}

	accumulated, eventCount, err := convert.AccumulateAnthropicStream(ctx, func() convert.AnthropicStream { return c.messageService(params.Model).NewStreaming(ctx, params) }, inferencegw.ProviderBedrock)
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
// Other text models use the appropriate native upstream API.
func (c *Connector) AnthropicMessagesStream(ctx context.Context, params anthropic.MessageNewParams) (<-chan inferencegw.AnthropicStreamEvent, error) {
	c.logger.Debug(ctx, "bedrock: AnthropicMessagesStream start",
		logging.Field{Key: "model", Value: params.Model},
		logging.Field{Key: "max_tokens", Value: fmt.Sprintf("%d", params.MaxTokens)},
		logging.Field{Key: "msg_count", Value: fmt.Sprintf("%d", len(params.Messages))},
	)

	if c.dispatchBackend(params.Model) == backendMantleOpenAIV1 {
		return bridge.MessagesStreamViaResponses(ctx, c, params)
	}
	if !isAnthropicModel(params.Model) {
		return bridge.MessagesStreamViaChat(ctx, c, params)
	}

	stream := c.messageService(params.Model).NewStreaming(ctx, params)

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
