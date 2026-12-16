package bedrock

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"math"
	"strings"
	"time"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	"github.com/aws/aws-sdk-go-v2/aws"
	runtime "github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/document"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
	"github.com/google/uuid"
	openai "github.com/openai/openai-go/v3"

	"github.com/runkora/kora/backend/internal/inferencegw"
	"github.com/runkora/kora/backend/internal/inferencegw/providers/convert"
)

// These models accept Converse but reject Bedrock's OpenAI wire format.
func usesConverse(id string) bool {
	base := stripRegionPrefix(id)
	return strings.HasPrefix(base, "amazon.nova-micro-") || strings.HasPrefix(base, "amazon.nova-lite-") ||
		strings.HasPrefix(base, "amazon.nova-pro-") || strings.HasPrefix(base, "amazon.nova-2-lite-") ||
		strings.HasPrefix(base, "mistral.pixtral-large-") || strings.HasPrefix(base, "mistral.mistral-large-2402")
}

func converseBlock(b anthropic.ContentBlockParamUnion) (types.ContentBlock, error) {
	switch {
	case b.OfText != nil:
		return &types.ContentBlockMemberText{Value: b.OfText.Text}, nil
	case b.OfToolUse != nil:
		t := b.OfToolUse
		return &types.ContentBlockMemberToolUse{Value: types.ToolUseBlock{Name: &t.Name, ToolUseId: &t.ID, Input: document.NewLazyDocument(t.Input)}}, nil
	case b.OfToolResult != nil:
		t := b.OfToolResult
		result := types.ToolResultBlock{ToolUseId: &t.ToolUseID}
		for _, part := range t.Content {
			if text := part.GetText(); text != nil {
				result.Content = append(result.Content, &types.ToolResultContentBlockMemberText{Value: *text})
			}
		}
		return &types.ContentBlockMemberToolResult{Value: result}, nil
	case b.OfImage != nil && b.OfImage.Source.OfBase64 != nil:
		source := b.OfImage.Source.OfBase64
		data, err := base64.StdEncoding.DecodeString(source.Data)
		if err != nil {
			return nil, &convert.TranslationError{Message: "invalid base64 image"}
		}
		return &types.ContentBlockMemberImage{Value: types.ImageBlock{Format: types.ImageFormat(strings.TrimPrefix(string(source.MediaType), "image/")), Source: &types.ImageSourceMemberBytes{Value: data}}}, nil
	default:
		return nil, &convert.TranslationError{Message: "unsupported Converse content block; provide images as base64"}
	}
}

func converseRequest(p openai.ChatCompletionNewParams) (*runtime.ConverseStreamInput, error) {
	// Reuse the existing Chat content and history mapping. Never apply Claude's
	// default output limit or cache placement to a different model.
	a, err := convert.OpenAIParamsToAnthropicParams(p)
	if err != nil {
		return nil, err
	}
	if a.OutputConfig.Format.Schema != nil {
		return nil, &convert.TranslationError{Message: "structured output is unavailable on this Converse route"}
	}
	cfg := &types.InferenceConfiguration{StopSequences: a.StopSequences}
	if p.MaxTokens.Valid() || p.MaxCompletionTokens.Valid() {
		limit := converseLimit(p.Model, a.MaxTokens)
		if limit <= 0 || limit > math.MaxInt32 {
			return nil, &convert.TranslationError{Message: "invalid max tokens"}
		}
		cfg.MaxTokens = aws.Int32(int32(limit))
	}
	if p.Temperature.Valid() {
		cfg.Temperature = aws.Float32(float32(p.Temperature.Value))
	}
	if p.TopP.Valid() {
		cfg.TopP = aws.Float32(float32(p.TopP.Value))
	}
	r := &runtime.ConverseStreamInput{ModelId: &p.Model, InferenceConfig: cfg}
	if err = converseHistory(r, a); err != nil {
		return nil, err
	}
	r.ToolConfig, err = converseTools(p)
	if err != nil {
		return nil, err
	}
	return r, nil
}

func converseHistory(r *runtime.ConverseStreamInput, a anthropic.MessageNewParams) error {
	for _, s := range a.System {
		r.System = append(r.System, &types.SystemContentBlockMemberText{Value: s.Text})
	}
	for _, m := range a.Messages {
		role := types.ConversationRole(m.Role)
		n := len(r.Messages)
		if n == 0 || r.Messages[n-1].Role != role {
			r.Messages = append(r.Messages, types.Message{Role: role})
		}
		dst := &r.Messages[len(r.Messages)-1]
		for _, b := range m.Content {
			block, err := converseBlock(b)
			if err != nil {
				return err
			}
			dst.Content = append(dst.Content, block)
		}
	}
	return nil
}

func converseTools(p openai.ChatCompletionNewParams) (*types.ToolConfiguration, error) {
	if len(p.Tools) > 0 && p.ToolChoice.OfAuto.Value != "none" {
		tc := &types.ToolConfiguration{}
		for _, t := range p.Tools {
			f := t.GetFunction()
			if f == nil {
				return nil, &convert.TranslationError{Message: "Converse requires function tools"}
			}
			schema := f.Parameters
			if schema == nil {
				schema = openai.FunctionParameters{"type": "object", "properties": map[string]any{}}
			}
			spec := types.ToolSpecification{Name: &f.Name, InputSchema: &types.ToolInputSchemaMemberJson{Value: document.NewLazyDocument(schema)}}
			if f.Description.Value != "" {
				spec.Description = aws.String(f.Description.Value)
			}
			tc.Tools = append(tc.Tools, &types.ToolMemberToolSpec{Value: spec})
		}
		if tool := p.ToolChoice.OfFunctionToolChoice; tool != nil {
			tc.ToolChoice = &types.ToolChoiceMemberTool{Value: types.SpecificToolChoice{Name: &tool.Function.Name}}
		} else if p.ToolChoice.OfAuto.Value == "required" {
			tc.ToolChoice = &types.ToolChoiceMemberAny{}
		}
		return tc, nil
	}
	return nil, nil
}

func (c *Connector) converseError(err error) error {
	var validation *types.ValidationException
	if errors.As(err, &validation) {
		return &inferencegw.ConnectorError{Provider: c.Name(), Code: "INVALID_REQUEST", Underlying: err, ProviderMessage: validation.ErrorMessage(), RequestRejected: true, HTTPStatus: 400}
	}
	return &inferencegw.ConnectorError{Provider: c.Name(), Code: "CONVERSE_ERROR", Underlying: err}
}

func (c *Connector) converse(ctx context.Context, p openai.ChatCompletionNewParams) (*inferencegw.OpenAIResult, error) {
	stream, err := c.converseStream(ctx, p)
	if err != nil {
		return nil, err
	}
	var acc openai.ChatCompletionAccumulator
	for ev := range stream {
		if ev.Err != nil {
			return nil, ev.Err
		}
		if len(acc.Choices) == 0 {
			inferencegw.NotifyAccepted(ctx)
		}
		if !acc.AddChunk(*ev.Chunk) {
			for range stream {
			}
			return nil, c.converseError(errors.New("invalid Converse stream"))
		}
	}
	return &inferencegw.OpenAIResult{Completion: &acc.ChatCompletion}, nil
}

func (c *Connector) converseStream(ctx context.Context, p openai.ChatCompletionNewParams) (<-chan inferencegw.OpenAIStreamResult, error) {
	req, err := converseRequest(p)
	if err != nil {
		return nil, convert.WrapTranslationError(c.Name(), err)
	}
	r, err := c.runtimeClient.ConverseStream(ctx, req)
	if err != nil {
		return nil, c.converseError(err)
	}
	stream := r.GetStream()
	ch := make(chan inferencegw.OpenAIStreamResult, 8)
	go func() {
		defer close(ch)
		defer stream.Close()
		state := converseState{id: "chatcmpl-" + uuid.NewString(), model: p.Model, created: time.Now().Unix(), toolIndex: -1}
		for event := range stream.Events() {
			if chunk := state.chunk(event); chunk != nil {
				select {
				case ch <- inferencegw.OpenAIStreamResult{Chunk: chunk}:
				case <-ctx.Done():
					return
				}
			}
		}
		err := stream.Err()
		if err == nil && !state.finished {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			select {
			case ch <- inferencegw.OpenAIStreamResult{Err: c.converseError(err)}:
			case <-ctx.Done():
			}
		}
	}()
	return ch, nil
}

type converseState struct {
	id, model          string
	created, toolIndex int64
	finished           bool
}

func (s *converseState) chunk(event types.ConverseStreamOutput) *openai.ChatCompletionChunk {
	r := &openai.ChatCompletionChunk{ID: s.id, Model: s.model, Created: s.created, Object: "chat.completion.chunk"}
	var choice openai.ChatCompletionChunkChoice
	switch e := event.(type) {
	case *types.ConverseStreamOutputMemberMessageStart:
		choice.Delta.Role = "assistant"
	case *types.ConverseStreamOutputMemberContentBlockStart:
		tool, ok := e.Value.Start.(*types.ContentBlockStartMemberToolUse)
		if !ok {
			return nil
		}
		s.toolIndex++
		choice.Delta.ToolCalls = []openai.ChatCompletionChunkChoiceDeltaToolCall{{Index: s.toolIndex, ID: aws.ToString(tool.Value.ToolUseId), Type: "function", Function: openai.ChatCompletionChunkChoiceDeltaToolCallFunction{Name: aws.ToString(tool.Value.Name)}}}
	case *types.ConverseStreamOutputMemberContentBlockDelta:
		switch v := e.Value.Delta.(type) {
		case *types.ContentBlockDeltaMemberText:
			choice.Delta.Content = v.Value
		case *types.ContentBlockDeltaMemberToolUse:
			choice.Delta.ToolCalls = []openai.ChatCompletionChunkChoiceDeltaToolCall{{Index: s.toolIndex, Function: openai.ChatCompletionChunkChoiceDeltaToolCallFunction{Arguments: aws.ToString(v.Value.Input)}}}
		default:
			return nil
		}
	case *types.ConverseStreamOutputMemberMessageStop:
		s.finished = true
		switch e.Value.StopReason {
		case "max_tokens", "model_context_window_exceeded":
			choice.FinishReason = "length"
		case "tool_use":
			choice.FinishReason = "tool_calls"
		case "content_filtered", "guardrail_intervened":
			choice.FinishReason = "content_filter"
		default:
			choice.FinishReason = "stop"
		}
	case *types.ConverseStreamOutputMemberMetadata:
		u := e.Value.Usage
		if u == nil {
			return nil
		}
		r.Usage = openai.CompletionUsage{PromptTokens: int64(aws.ToInt32(u.InputTokens)), CompletionTokens: int64(aws.ToInt32(u.OutputTokens)), TotalTokens: int64(aws.ToInt32(u.TotalTokens))}
		return r
	default:
		return nil
	}
	r.Choices = []openai.ChatCompletionChunkChoice{choice}
	return r
}

func converseLimit(id string, limit int64) int64 {
	// Nova v1 rejects larger upper bounds, including Claude Code's
	// default 32K. Never raise a smaller caller limit.
	switch stripRegionPrefix(id) {
	case "amazon.nova-micro-v1:0", "amazon.nova-lite-v1:0", "amazon.nova-pro-v1:0":
		limit = min(limit, 10000)
	}
	return limit
}
