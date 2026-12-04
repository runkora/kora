package bedrock

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	openaiopt "github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/responses"

	"github.com/runkora/kora/backend/internal/inferencegw"
	"github.com/runkora/kora/backend/internal/inferencegw/providers/bifrostbridge"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const (
	bridgeStreamBuffer = 32

	logKeyModel = "model"
	logKeyTools = "tools"
	logKeyError = "error"
)

type responseStream interface {
	Next() bool
	Current() responses.ResponseStreamEventUnion
	Err() error
	Close() error
}

// bridgeModel excludes models the registry routes to Mantle, even when they are
// on the allow-list.
func (c *Connector) bridgeModel(modelID string) (messagesModel, bool) {
	if c.dispatchBackend(modelID) != backendOpenAICompat {
		return messagesModel{}, false
	}
	return messagesModelFor(modelID)
}

func (c *Connector) bridgeMessagesOrRefuse(ctx context.Context, params anthropic.MessageNewParams) (*anthropic.Message, error) {
	m, ok := c.bridgeModel(params.Model)
	if !ok {
		return nil, errMessagesUnsupported(params.Model)
	}
	return c.bridgeMessages(ctx, params, m)
}

func (c *Connector) bridgeMessagesStreamOrRefuse(ctx context.Context, params anthropic.MessageNewParams) (<-chan inferencegw.AnthropicStreamEvent, error) {
	m, ok := c.bridgeModel(params.Model)
	if !ok {
		return nil, errMessagesUnsupported(params.Model)
	}
	return c.bridgeMessagesStream(ctx, params, m)
}

// bridgeMessages streams from Bedrock and folds the events, as the Claude path
// does, so one code path serves both calls.
func (c *Connector) bridgeMessages(ctx context.Context, params anthropic.MessageNewParams, m messagesModel) (*anthropic.Message, error) {
	// Stop the upstream stream when the fold ends early.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ch, err := c.bridgeMessagesStream(ctx, params, m)
	if err != nil {
		return nil, err
	}
	return foldBridgeStream(ch)
}

func foldBridgeStream(ch <-chan inferencegw.AnthropicStreamEvent) (*anthropic.Message, error) {
	var msg anthropic.Message
	for ev := range ch {
		if ev.Err != nil {
			return nil, ev.Err
		}
		if err := msg.Accumulate(ev.Event); err != nil {
			return nil, mapBridgeError(fmt.Errorf("%w: accumulate: %w", bifrostbridge.ErrUpstream, err))
		}
	}
	return &msg, nil
}

// bridgeMessagesStream returns an error from opening the stream (e.g. 429 or an
// unsupported API) directly, not through the channel, so the router can retry or
// try the next target. openai-go reports it through Err right after NewStreaming.
func (c *Connector) bridgeMessagesStream(ctx context.Context, params anthropic.MessageNewParams, m messagesModel) (<-chan inferencegw.AnthropicStreamEvent, error) {
	conv, body, err := bifrostbridge.Open(ctx, params, m.requestOptions(c.cacheKey(ctx, m)))
	if err != nil {
		return nil, mapBridgeError(err)
	}
	if len(conv.Dropped) > 0 {
		c.logger.Debug(ctx, "bedrock: Messages bridge dropped tools",
			logging.Field{Key: logKeyModel, Value: params.Model},
			logging.Field{Key: logKeyTools, Value: strings.Join(conv.Dropped, ",")},
		)
	}

	stream := c.openaiClient.Responses.NewStreaming(ctx, responses.ResponseNewParams{}, openaiopt.WithRequestBody("application/json", body))
	if err = stream.Err(); err != nil {
		_ = stream.Close()
		conv.Close()
		c.logger.Error(ctx, "bedrock: Messages bridge open error",
			logging.Field{Key: logKeyError, Value: err.Error()},
		)
		return nil, mapBridgeError(err)
	}

	ch := make(chan inferencegw.AnthropicStreamEvent, bridgeStreamBuffer)
	go c.pumpBridgeStream(ctx, conv, stream, ch)
	return ch, nil
}

// pumpBridgeStream closes ch, the stream and the conversion on exit. Its first
// event tells the non-stream handler that Bedrock accepted the request.
func (c *Connector) pumpBridgeStream(ctx context.Context, conv *bifrostbridge.Conversion, stream responseStream, ch chan<- inferencegw.AnthropicStreamEvent) {
	defer close(ch)
	defer func() { _ = stream.Close() }()
	defer conv.Close()

	adapter := bifrostbridge.NewStreamAdapter(conv)
	accepted := false
	for stream.Next() {
		events, err := adapter.Push([]byte(stream.Current().RawJSON()))
		if err != nil {
			c.sendBridgeError(ctx, ch, err)
			return
		}
		if !accepted {
			inferencegw.NotifyAccepted(ctx)
			accepted = true
		}
		for _, ev := range events {
			if !sendBridgeEvent(ctx, ch, inferencegw.AnthropicStreamEvent{Event: ev}) {
				return
			}
		}
	}
	if err := stream.Err(); err != nil && !errors.Is(err, io.EOF) {
		c.sendBridgeError(ctx, ch, err)
		return
	}
	if err := adapter.Finish(); err != nil {
		c.sendBridgeError(ctx, ch, err)
	}
}

func (c *Connector) sendBridgeError(ctx context.Context, ch chan<- inferencegw.AnthropicStreamEvent, err error) {
	c.logger.Error(ctx, "bedrock: Messages bridge stream error",
		logging.Field{Key: logKeyError, Value: err.Error()},
	)
	sendBridgeEvent(ctx, ch, inferencegw.AnthropicStreamEvent{Err: mapBridgeError(err)})
}

func sendBridgeEvent(ctx context.Context, ch chan<- inferencegw.AnthropicStreamEvent, ev inferencegw.AnthropicStreamEvent) bool {
	select {
	case ch <- ev:
		return true
	case <-ctx.Done():
		return false
	}
}
