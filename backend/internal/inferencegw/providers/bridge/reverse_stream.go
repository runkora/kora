package bridge

import (
	"context"

	"errors"
	"io"
	"maps"
	"slices"
	"strings"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"

	"github.com/runkora/kora/backend/internal/inferencegw"
	"github.com/runkora/kora/backend/internal/inferencegw/providers/convert"
)

// Drain after cancellation or a conversion error. SDK readers may still be
// sending buffered events and must be able to close their response bodies.
func relay[I, O any](ctx context.Context, in <-chan I, run func(func(O) error) error, fail func(error) O) <-chan O {
	out := make(chan O, 8)
	go func() {
		send := func(v O) error {
			select {
			case out <- v:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if err := run(send); err != nil {
			_ = send(fail(err))
		}
		close(out)
		for range in {
		}
	}()
	return out
}

type messageEvent = inferencegw.AnthropicStreamEvent
type chatEvent = inferencegw.OpenAIStreamResult

func MessagesStreamViaChat(ctx context.Context, c chatTarget, p anthropic.MessageNewParams) (<-chan messageEvent, error) {
	if err := convert.CheckMessages(ctx, c.Name(), &p); err != nil {
		return nil, err
	}
	q, err := messagesRequest(p)
	if err != nil {
		return nil, convert.WrapTranslationError(c.Name(), err)
	}
	q.StreamOptions.IncludeUsage = openai.Bool(true)
	in, err := c.ChatCompletionStream(ctx, q)
	if err != nil {
		return nil, err
	}
	return relay(ctx, in, func(send func(messageEvent) error) error {
		s := messageStream{send: send}
		var acc openai.ChatCompletionAccumulator
		for v := range in {
			if v.Err != nil {
				return v.Err
			}
			if v.Chunk == nil || !acc.AddChunk(*v.Chunk) {
				return invalidReply(c.Name(), errors.New("inconsistent chat stream"))
			}
			if !s.started {
				if err := s.start(v.Chunk); err != nil {
					return err
				}
			}
			for _, ch := range v.Chunk.Choices {
				if err := s.block("thinking", convert.ChatReasoning(ch.Delta.JSON.ExtraFields)); err != nil {
					return err
				}
				if err := s.text(ch.Delta.Content + ch.Delta.Refusal); err != nil {
					return err
				}
			}
		}
		msg, err := chatMessage(&acc.ChatCompletion)
		if err != nil {
			return invalidReply(c.Name(), err)
		}
		return s.finish(msg)
	}, func(err error) messageEvent { return messageEvent{Err: err} }), nil
}

type messageStream struct {
	send    func(messageEvent) error
	started bool
	// open is the type of the open text or thinking block, or empty.
	open  string
	index int
}

func (s *messageStream) emit(kind string, data object) error {
	data["type"] = kind
	if strings.HasPrefix(kind, "content_block_") {
		data["index"] = s.index
	}
	ev, err := transcode[anthropic.MessageStreamEventUnion](data)
	if err != nil {
		return err
	}
	return s.send(messageEvent{Event: ev})
}

func (s *messageStream) start(c *openai.ChatCompletionChunk) error {
	s.started = true
	return s.emit("message_start", object{"message": object{"id": c.ID, "model": c.Model, "type": "message", "role": "assistant", "content": []any{}, "stop_reason": nil, "stop_sequence": nil, "usage": object{"input_tokens": 0, "output_tokens": 0}}})
}

func (s *messageStream) text(text string) error {
	return s.block("text", text)
}

// block streams text into a text or thinking block. A change of type closes the
// open block. A thinking block from a Chat target has no signature.
func (s *messageStream) block(kind, text string) error {
	if text == "" {
		return nil
	}
	if s.open != kind {
		if err := s.closeBlock(); err != nil {
			return err
		}
		start := object{"type": kind, kind: ""}
		if kind == "thinking" {
			start["signature"] = ""
		}
		if err := s.emit("content_block_start", object{"content_block": start}); err != nil {
			return err
		}
		s.open = kind
	}
	return s.emit("content_block_delta", object{"delta": object{"type": kind + "_delta", kind: text}})
}

func (s *messageStream) closeBlock() error {
	if s.open != "" {
		if err := s.emit("content_block_stop", object{}); err != nil {
			return err
		}
		s.index++
		s.open = ""
	}
	return nil
}

func (s *messageStream) finish(msg anthropic.Message) error {
	if err := s.closeBlock(); err != nil {
		return err
	}
	// Parallel tool deltas may interleave. Emit each complete block contiguously.
	for _, block := range msg.Content {
		if block.Type != "tool_use" {
			continue
		}
		if err := s.tool(block.ID, block.Name, string(block.Input)); err != nil {
			return err
		}
	}
	if err := s.emit("message_delta", object{"delta": object{"stop_reason": msg.StopReason, "stop_sequence": nil}, "usage": object{"input_tokens": msg.Usage.InputTokens, "output_tokens": msg.Usage.OutputTokens, "cache_read_input_tokens": msg.Usage.CacheReadInputTokens}}); err != nil {
		return err
	}
	return s.emit("message_stop", object{})
}

func ChatStreamViaResponses(ctx context.Context, c responsesTarget, p openai.ChatCompletionNewParams) (<-chan chatEvent, error) {
	q, err := chatRequestForRoute(ctx, c, p)
	if err != nil {
		return nil, convert.WrapTranslationError(c.Name(), err)
	}
	in, err := c.ResponsesStream(ctx, q)
	if err != nil {
		return nil, err
	}
	return relay(ctx, in, func(send func(chatEvent) error) error {
		var id string
		model := p.Model
		var created int64
		var sent, refused strings.Builder
		var items completedItems
		for v := range in {
			if v.Err != nil {
				return v.Err
			}
			ev := v.Event
			if ev.Response.ID != "" {
				id = ev.Response.ID
				created = int64(ev.Response.CreatedAt)
				model = ev.Response.Model
			}
			chunk := &openai.ChatCompletionChunk{ID: id, Model: model, Created: created, Object: "chat.completion.chunk", Choices: []openai.ChatCompletionChunkChoice{{Index: 0}}}
			choice := &chunk.Choices[0]
			done := false
			switch ev.Type {
			case "response.created":
				choice.Delta.Role = "assistant"
			case "response.output_item.done":
				items.add(&ev)
				continue
			case "response.refusal.delta":
				choice.Delta.Refusal = ev.Delta
				refused.WriteString(ev.Delta)
			case "response.output_text.delta":
				choice.Delta.Content = ev.Delta
				sent.WriteString(ev.Delta)
			case "response.completed", "response.incomplete":
				if err := items.finish(chunk, &ev.Response, sent.String(), refused.String()); err != nil {
					return invalidReply(c.Name(), err)
				}
				done = true
			case "error", "response.failed":
				return invalidReply(c.Name(), errors.New("upstream response failed"))
			default:
				continue
			}
			if err := send(chatEvent{Chunk: chunk}); err != nil {
				return err
			}
			if done {
				return nil
			}
		}
		return invalidReply(c.Name(), io.ErrUnexpectedEOF)
	}, func(err error) chatEvent { return chatEvent{Err: err} }), nil
}

// Some compatible endpoints omit output on the terminal event. Keep completed
// items by output index without appending a second copy of a final snapshot.
type completedItems map[int64]responses.ResponseOutputItemUnion

func (items *completedItems) add(ev *responses.ResponseStreamEventUnion) {
	if *items == nil {
		*items = completedItems{}
	}
	(*items)[ev.OutputIndex] = ev.Item
}
func (items completedItems) restore(r *responses.Response) {
	if len(items) == 0 {
		return
	}
	for _, index := range slices.Sorted(maps.Keys(items)) {
		if index >= int64(len(r.Output)) {
			r.Output = append(r.Output, items[index])
		}
	}
}

func MessagesStreamViaResponses(ctx context.Context, c responsesTarget, p anthropic.MessageNewParams) (<-chan messageEvent, error) {
	if err := convert.CheckMessages(ctx, c.Name(), &p); err != nil {
		return nil, err
	}
	q, err := messagesResponsesRequest(p)
	if err != nil {
		return nil, convert.WrapTranslationError(c.Name(), err)
	}
	in, err := c.ResponsesStream(ctx, q)
	if err != nil {
		return nil, err
	}
	return relay(ctx, in, func(send func(messageEvent) error) error {
		s := responseMessageStream{messageStream: messageStream{send: send}}
		for v := range in {
			if v.Err != nil {
				return v.Err
			}
			done, err := s.next(&v.Event)
			if err != nil {
				return invalidReply(c.Name(), err)
			}
			if done {
				return nil
			}
		}
		return invalidReply(c.Name(), io.ErrUnexpectedEOF)
	}, func(err error) messageEvent { return messageEvent{Err: err} }), nil
}

type responseMessageStream struct {
	messageStream
	items    completedItems
	sent     strings.Builder
	itemText strings.Builder
	emitted  map[string]bool
}

func (s *responseMessageStream) next(ev *responses.ResponseStreamEventUnion) (bool, error) {
	if ev.Type == "error" || ev.Type == "response.failed" {
		return false, errors.New("upstream response failed")
	}
	if !s.started {
		if err := s.start(&openai.ChatCompletionChunk{ID: ev.Response.ID, Model: ev.Response.Model}); err != nil {
			return false, err
		}
	}
	switch ev.Type {
	case "response.output_text.delta", "response.refusal.delta":
		s.itemText.WriteString(ev.Delta)
		s.sent.WriteString(ev.Delta)
		return false, s.text(ev.Delta)
	case "response.output_item.done":
		s.items.add(ev)
		return false, s.completedItem(&ev.Item)
	case "response.completed", "response.incomplete":
		s.items.restore(&ev.Response)
		msg, err := responseMessage(&ev.Response)
		if err != nil {
			return false, err
		}
		if err := s.replayRemaining(msg.Content); err != nil {
			return false, err
		}
		msg.Content = nil
		return true, s.finish(msg)
	}
	return false, nil
}

func (s *messageStream) tool(id, name, args string) error {
	if err := s.emit("content_block_start", object{"content_block": object{"type": "tool_use", "id": id, "name": name, "input": object{}}}); err != nil {
		return err
	}
	if err := s.emit("content_block_delta", object{"delta": object{"type": "input_json_delta", "partial_json": args}}); err != nil {
		return err
	}
	if err := s.emit("content_block_stop", object{}); err != nil {
		return err
	}
	s.index++
	return nil
}

func (s *responseMessageStream) replayRemaining(blocks []anthropic.ContentBlockUnion) error {
	remaining := s.sent.String()
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if strings.HasPrefix(remaining, b.Text) {
				remaining = remaining[len(b.Text):]
				continue
			}
			rest, ok := strings.CutPrefix(b.Text, remaining)
			if !ok {
				return errors.New("inconsistent response text")
			}
			remaining = ""
			if err := s.text(rest); err != nil {
				return err
			}
		case "tool_use":
			if s.emitted[b.ID] {
				continue
			}
			if err := s.closeBlock(); err != nil {
				return err
			}
			if err := s.tool(b.ID, b.Name, string(b.Input)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (items completedItems) finish(chunk *openai.ChatCompletionChunk, r *responses.Response, sent, refused string) error {
	items.restore(r)
	final, err := responseChat(r)
	if err != nil {
		return err
	}
	return finishChatChunk(chunk, &final, sent, refused)
}

func finishChatChunk(chunk *openai.ChatCompletionChunk, final *openai.ChatCompletion, sent, refused string) error {
	choice := &chunk.Choices[0]
	msg := final.Choices[0].Message
	text, textOK := strings.CutPrefix(msg.Content, sent)
	refusal, refusalOK := strings.CutPrefix(msg.Refusal, refused)
	if (!textOK && msg.Content != "") || (!refusalOK && msg.Refusal != "") {
		return errors.New("inconsistent response deltas")
	}
	choice.Delta.Content = text
	choice.Delta.Refusal = refusal
	for i, tc := range msg.ToolCalls {
		choice.Delta.ToolCalls = append(choice.Delta.ToolCalls, openai.ChatCompletionChunkChoiceDeltaToolCall{
			Index: int64(i), ID: tc.ID, Type: "function", Function: openai.ChatCompletionChunkChoiceDeltaToolCallFunction{Name: tc.Function.Name, Arguments: tc.Function.Arguments},
		})
	}
	choice.FinishReason = final.Choices[0].FinishReason
	chunk.Usage = final.Usage
	return nil
}

func (s *responseMessageStream) completedItem(t *responses.ResponseOutputItemUnion) error {
	if t.Type == "message" {
		var text strings.Builder
		for _, part := range t.Content {
			text.WriteString(part.Text)
			text.WriteString(part.Refusal)
		}
		rest, ok := strings.CutPrefix(text.String(), s.itemText.String())
		s.itemText.Reset()
		if !ok {
			return errors.New("inconsistent response item text")
		}
		if rest != "" {
			s.sent.WriteString(rest)
			return s.text(rest)
		}
		return nil
	}
	if t.Type == "function_call" && t.Status == completedCall {
		if err := s.closeBlock(); err != nil {
			return err
		}

		if s.emitted[t.CallID] {
			return errors.New("duplicate function call")
		}
		if s.emitted == nil {
			s.emitted = map[string]bool{}
		}
		s.emitted[t.CallID] = true
		args, err := checkedArguments(t.CallID, t.Name, t.Arguments.OfString)
		if err != nil {
			return err
		}
		return s.tool(t.CallID, t.Name, args)
	}
	return nil
}
