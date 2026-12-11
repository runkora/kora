package bifrostbridge

import (
	"fmt"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	anthropicbf "github.com/maximhq/bifrost/core/providers/anthropic"
	"github.com/maximhq/bifrost/core/schemas"
)

// eventAliases renames Kimi K3.1's response.reasoning.{delta,done} events:
// bifrost v1.16.0 has no case for them, so the thinking block would be empty.
var eventAliases = map[schemas.ResponsesStreamResponseType]schemas.ResponsesStreamResponseType{
	"response.reasoning.delta": schemas.ResponsesStreamResponseTypeReasoningTextDelta,
	"response.reasoning.done":  schemas.ResponsesStreamResponseTypeReasoningTextDone,
}

// StreamAdapter converts the Responses events of one Conversion into Anthropic
// stream events; call Push for each event in order.
type StreamAdapter struct {
	c        *Conversion
	terminal bool
	emitted  int          // content blocks sent to the client
	index    map[int]int  // upstream block index to client block index
	dropped  map[int]bool // upstream blocks that KeepThinking removed
}

// NewStreamAdapter returns an adapter for c.
func NewStreamAdapter(c *Conversion) *StreamAdapter {
	return &StreamAdapter{c: c, index: map[int]int{}, dropped: map[int]bool{}}
}

// Push converts one Responses event (its JSON data) into zero or more Anthropic
// events. An error or failed event returns an error wrapping ErrUpstream.
func (a *StreamAdapter) Push(rawEvent []byte) ([]anthropic.MessageStreamEventUnion, error) {
	r, err := decodeEvent(rawEvent)
	if err != nil {
		return nil, err
	}
	if err = a.observe(r); err != nil {
		return nil, err
	}
	var out []anthropic.MessageStreamEventUnion
	for _, ev := range anthropicbf.ToAnthropicResponsesStreamResponse(a.c.ctx, r) {
		rendered, renderErr := a.render(ev)
		if renderErr != nil {
			return nil, renderErr
		}
		out = append(out, rendered...)
	}
	return out, nil
}

// Finish reports a stream that ended without a terminal event.
func (a *StreamAdapter) Finish() error {
	if !a.terminal {
		return ErrTruncated
	}
	return nil
}

func decodeEvent(raw []byte) (*schemas.BifrostResponsesStreamResponse, error) {
	var r schemas.BifrostResponsesStreamResponse
	if err := schemas.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("%w: decode event: %w", ErrUpstream, err)
	}
	if renamed, ok := eventAliases[r.Type]; ok {
		r.Type = renamed
	}
	return &r, nil
}

func (a *StreamAdapter) observe(r *schemas.BifrostResponsesStreamResponse) error {
	switch r.Type {
	case schemas.ResponsesStreamResponseTypeError, schemas.ResponsesStreamResponseTypeFailed:
		a.terminal = true
		return fmt.Errorf("%w: %s", ErrUpstream, upstreamMessage(r))
	case schemas.ResponsesStreamResponseTypeCompleted, schemas.ResponsesStreamResponseTypeIncomplete:
		a.terminal = true
	}
	return nil
}

func upstreamMessage(r *schemas.BifrostResponsesStreamResponse) string {
	switch {
	case r.Response != nil && r.Response.Error != nil:
		return r.Response.Error.Message
	case r.Message != nil:
		return *r.Message
	}
	return string(r.Type)
}

func (a *StreamAdapter) render(ev *anthropicbf.AnthropicStreamEvent) ([]anthropic.MessageStreamEventUnion, error) {
	if ev == nil || !a.remap(ev) {
		return nil, nil
	}
	a.restoreName(ev)
	var events []*anthropicbf.AnthropicStreamEvent
	if ev.Type == anthropicbf.AnthropicStreamEventTypeMessageDelta && a.emitted == 0 {
		events = a.emptyTextBlock()
	}
	events = append(events, ev)
	out := make([]anthropic.MessageStreamEventUnion, 0, len(events))
	for _, e := range events {
		u, err := toUnion(e)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, nil
}

func (a *StreamAdapter) remap(ev *anthropicbf.AnthropicStreamEvent) bool {
	if ev.Index == nil {
		return true
	}
	upstream := *ev.Index
	if ev.Type == anthropicbf.AnthropicStreamEventTypeContentBlockStart {
		if !a.c.opt.KeepThinking && isThinkingBlock(ev.ContentBlock) {
			a.dropped[upstream] = true
			return false
		}
		a.dropped[upstream] = false
		a.index[upstream] = a.emitted
		a.emitted++
	}
	if a.dropped[upstream] {
		return false
	}
	if client, ok := a.index[upstream]; ok {
		ev.Index = &client
	}
	return true
}

func isThinkingBlock(block *anthropicbf.AnthropicContentBlock) bool {
	return block != nil &&
		(block.Type == anthropicbf.AnthropicContentBlockTypeThinking || block.Type == anthropicbf.AnthropicContentBlockTypeRedactedThinking)
}

func (a *StreamAdapter) restoreName(ev *anthropicbf.AnthropicStreamEvent) {
	if ev.ContentBlock == nil || ev.ContentBlock.Name == nil {
		return
	}
	if original, ok := a.c.aliases[*ev.ContentBlock.Name]; ok {
		ev.ContentBlock.Name = &original
	}
}

// emptyTextBlock: Claude Code needs at least one content block, so an empty
// response gets one empty text block.
func (a *StreamAdapter) emptyTextBlock() []*anthropicbf.AnthropicStreamEvent {
	a.emitted++
	first := 0
	return []*anthropicbf.AnthropicStreamEvent{
		{
			Type:         anthropicbf.AnthropicStreamEventTypeContentBlockStart,
			Index:        &first,
			ContentBlock: &anthropicbf.AnthropicContentBlock{Type: anthropicbf.AnthropicContentBlockTypeText, Text: new("")},
		},
		{Type: anthropicbf.AnthropicStreamEventTypeContentBlockStop, Index: &first},
	}
}

func toUnion(ev *anthropicbf.AnthropicStreamEvent) (anthropic.MessageStreamEventUnion, error) {
	var u anthropic.MessageStreamEventUnion
	b, err := schemas.Marshal(ev)
	if err != nil {
		return u, fmt.Errorf("%w: encode event: %w", ErrConversion, err)
	}
	if err = u.UnmarshalJSON(b); err != nil {
		return u, fmt.Errorf("%w: decode event: %w", ErrConversion, err)
	}
	return u, nil
}
