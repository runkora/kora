package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"

	"github.com/runkora/kora/backend/internal/inferencegw"
	"github.com/runkora/kora/backend/internal/inferencegw/providers/convert"
)

type chatTarget interface {
	Name() inferencegw.ProviderName
	ChatCompletion(context.Context, openai.ChatCompletionNewParams) (*inferencegw.OpenAIResult, error)
	ChatCompletionStream(context.Context, openai.ChatCompletionNewParams) (<-chan inferencegw.OpenAIStreamResult, error)
}

type responsesTarget interface {
	Name() inferencegw.ProviderName
	Responses(context.Context, responses.ResponseNewParams) (*inferencegw.ResponsesResult, error)
	ResponsesStream(context.Context, responses.ResponseNewParams) (<-chan inferencegw.ResponsesStreamResult, error)
}

func invalidReply(provider inferencegw.ProviderName, err error) error {
	return &inferencegw.ConnectorError{Provider: provider, Code: "INVALID_RESPONSE", Underlying: err}
}

func MessagesViaChat(ctx context.Context, c chatTarget, p anthropic.MessageNewParams) (*anthropic.Message, error) {
	if err := convert.CheckMessages(ctx, c.Name(), &p); err != nil {
		return nil, err
	}
	q, err := messagesRequest(p)
	if err != nil {
		return nil, convert.WrapTranslationError(c.Name(), err)
	}
	r, err := c.ChatCompletion(ctx, q)
	if err != nil {
		return nil, err
	}
	msg, err := chatMessage(r.Completion)
	if err != nil {
		return nil, invalidReply(c.Name(), err)
	}
	return &msg, nil
}

func checkedArguments(id, name, args string) (string, error) {
	args = strings.TrimSpace(args)
	if args == "" {
		args = "{}"
	}
	if id == "" || name == "" || args[0] != '{' || !json.Valid([]byte(args)) {
		return "", errors.New("invalid function call")
	}
	return args, nil
}

func toolBlock(id, name, args string) (object, error) {
	args, err := checkedArguments(id, name, args)
	if err != nil {
		return nil, err
	}
	return object{"type": "tool_use", "id": id, "name": name, "input": json.RawMessage(args)}, nil
}

func message(id, model, stop string, blocks []object, input, cached, output int64) (anthropic.Message, error) {
	if blocks == nil {
		blocks = []object{}
	}
	return transcode[anthropic.Message](object{
		"id": id, "type": "message", "role": "assistant", "model": model, "content": blocks, "stop_reason": stop, "stop_sequence": nil,
		"usage": object{"input_tokens": max(0, input-cached), "cache_read_input_tokens": cached, "output_tokens": output},
	})
}

func chatMessage(r *openai.ChatCompletion) (anthropic.Message, error) {
	if len(r.Choices) == 0 || r.Choices[0].FinishReason == "" {
		return anthropic.Message{}, io.ErrUnexpectedEOF
	}
	choice := r.Choices[0]
	var blocks []object
	if thinking := convert.ChatReasoning(choice.Message.JSON.ExtraFields); thinking != "" {
		blocks = append(blocks, object{"type": "thinking", "thinking": thinking, "signature": ""})
	}
	if text := choice.Message.Content + choice.Message.Refusal; text != "" {
		blocks = append(blocks, object{"type": "text", "text": text})
	}
	stop := "end_turn"
	switch choice.FinishReason {
	case "length":
		stop = "max_tokens"
	case "content_filter":
		stop = "refusal"
	default:
		for _, tc := range choice.Message.ToolCalls {
			b, err := toolBlock(tc.ID, tc.Function.Name, tc.Function.Arguments)
			if err != nil {
				return anthropic.Message{}, err
			}
			blocks = append(blocks, b)
			stop = "tool_use"
		}
	}
	u := r.Usage
	return message(r.ID, r.Model, stop, blocks, u.PromptTokens, u.PromptTokensDetails.CachedTokens, u.CompletionTokens)
}

func MessagesViaResponses(ctx context.Context, c responsesTarget, p anthropic.MessageNewParams) (*anthropic.Message, error) {
	if err := convert.CheckMessages(ctx, c.Name(), &p); err != nil {
		return nil, err
	}
	q, err := messagesResponsesRequest(p)
	if err != nil {
		return nil, convert.WrapTranslationError(c.Name(), err)
	}
	r, err := c.Responses(ctx, q)
	if err != nil {
		return nil, err
	}
	msg, err := responseMessage(r.Response)
	if err != nil {
		return nil, invalidReply(c.Name(), err)
	}
	return &msg, nil
}

const completedCall = "completed"

func responseMessage(r *responses.Response) (anthropic.Message, error) {
	if r.Status != responses.ResponseStatusCompleted && r.Status != responses.ResponseStatusIncomplete {
		return anthropic.Message{}, errors.New("unsuccessful upstream response")
	}
	stop := "end_turn"
	var blocks []object
	for _, item := range r.Output {
		switch item.Type {
		case "message":
			for _, p := range item.Content {
				if p.Type == "refusal" {
					stop = "refusal"
				}
				if text := p.Text + p.Refusal; text != "" {
					blocks = append(blocks, object{"type": "text", "text": text})
				}
			}
		case "function_call":
			if r.Status == responses.ResponseStatusIncomplete && item.Status != completedCall {
				continue
			}
			b, err := toolBlock(item.CallID, item.Name, item.Arguments.OfString)
			if err != nil {
				return anthropic.Message{}, err
			}
			blocks = append(blocks, b)
			stop = "tool_use"
		}
	}
	if r.Status == responses.ResponseStatusIncomplete {
		stop = "max_tokens"
		if r.IncompleteDetails.Reason == "content_filter" {
			stop = "refusal"
		}
	}
	u := r.Usage
	return message(r.ID, r.Model, stop, blocks, u.InputTokens, u.InputTokensDetails.CachedTokens, u.OutputTokens)
}

func ChatViaResponses(ctx context.Context, c responsesTarget, p openai.ChatCompletionNewParams) (*inferencegw.OpenAIResult, error) {
	q, err := chatRequestForRoute(ctx, c, p)
	if err != nil {
		return nil, convert.WrapTranslationError(c.Name(), err)
	}
	r, err := c.Responses(ctx, q)
	if err != nil {
		return nil, err
	}
	completion, err := responseChat(r.Response)
	if err != nil {
		return nil, invalidReply(c.Name(), err)
	}
	return &inferencegw.OpenAIResult{Completion: &completion}, nil
}

func responseChat(r *responses.Response) (openai.ChatCompletion, error) {
	if r.Status != responses.ResponseStatusCompleted && r.Status != responses.ResponseStatusIncomplete {
		return openai.ChatCompletion{}, errors.New("unsuccessful upstream response")
	}
	var text, refusal strings.Builder
	msg := openai.ChatCompletionMessage{Role: "assistant"}
	finish := "stop"
	for _, item := range r.Output {
		switch item.Type {
		case "function_call":
			if r.Status == responses.ResponseStatusIncomplete && item.Status != completedCall {
				continue
			}
			if item.Name == "" || item.CallID == "" {
				return openai.ChatCompletion{}, errors.New("invalid function call")
			}
			msg.ToolCalls = append(msg.ToolCalls, openai.ChatCompletionMessageToolCallUnion{ID: item.CallID, Type: "function", Function: openai.ChatCompletionMessageFunctionToolCallFunction{Name: item.Name, Arguments: item.Arguments.OfString}})
			finish = "tool_calls"
		case "message":
			for _, part := range item.Content {
				text.WriteString(part.Text)
				refusal.WriteString(part.Refusal)
			}
		}
	}
	msg.Content = text.String()
	msg.Refusal = refusal.String()
	if r.Status == responses.ResponseStatusIncomplete {
		finish = "length"
		if r.IncompleteDetails.Reason == "content_filter" {
			finish = "content_filter"
		}
	}
	u := r.Usage
	return openai.ChatCompletion{ID: r.ID, Model: r.Model, Created: int64(r.CreatedAt), Object: "chat.completion",
		Choices: []openai.ChatCompletionChoice{{Message: msg, FinishReason: finish}},
		Usage: openai.CompletionUsage{PromptTokens: u.InputTokens, CompletionTokens: u.OutputTokens, TotalTokens: u.InputTokens + u.OutputTokens,
			PromptTokensDetails:     openai.CompletionUsagePromptTokensDetails{CachedTokens: u.InputTokensDetails.CachedTokens},
			CompletionTokensDetails: openai.CompletionUsageCompletionTokensDetails{ReasoningTokens: u.OutputTokensDetails.ReasoningTokens}}}, nil
}
