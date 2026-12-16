package bedrock

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/runkora/kora/backend/internal/inferencegw"
	"io"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
	openai "github.com/openai/openai-go/v3"
)

func TestConverseHistoryAndLimits(t *testing.T) {
	var p openai.ChatCompletionNewParams
	err := json.Unmarshal([]byte(`{"model":"eu.amazon.nova-micro-v1:0","max_completion_tokens":32000,
 "messages":[{"role":"developer","content":"rules"},{"role":"user","content":"ping"},
 {"role":"assistant","tool_calls":[{"type":"function","id":"a","function":{"name":"read","arguments":"{}"}}]},
 {"role":"tool","tool_call_id":"a","content":"ok"}],
 "tools":[{"type":"function","function":{"name":"read","parameters":{"type":"object"}}}]}`), &p)
	if err != nil {
		t.Fatal(err)
	}
	q, err := converseRequest(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(q.System) != 1 || len(q.Messages) != 3 || len(q.ToolConfig.Tools) != 1 || aws.ToInt32(q.InferenceConfig.MaxTokens) != 10000 {
		t.Fatalf("Converse request %+v", q)
	}
	if got := q.Messages[2].Content[0].(*types.ContentBlockMemberToolResult); aws.ToString(got.Value.ToolUseId) != "a" {
		t.Fatal("tool id lost")
	}
	p.ToolChoice.OfAuto = openai.String("none")
	if _, err := converseRequest(p); err == nil {
		t.Fatal("accepted tool history with disabled tools")
	}
	if converseLimit(p.Model, 64) != 64 || converseLimit("eu.amazon.nova-2-lite-v1:0", 32000) != 32000 {
		t.Fatal("unrelated limit changed")
	}
}

func TestConverseStreamMapsToolAndUsage(t *testing.T) {
	s := converseState{id: "abc", model: "nova"}
	var acc openai.ChatCompletionAccumulator
	for _, event := range []types.ConverseStreamOutput{
		&types.ConverseStreamOutputMemberMessageStart{},
		&types.ConverseStreamOutputMemberContentBlockStart{Value: types.ContentBlockStartEvent{Start: &types.ContentBlockStartMemberToolUse{Value: types.ToolUseBlockStart{ToolUseId: aws.String("a"), Name: aws.String("read")}}}},
		&types.ConverseStreamOutputMemberContentBlockDelta{Value: types.ContentBlockDeltaEvent{Delta: &types.ContentBlockDeltaMemberToolUse{Value: types.ToolUseBlockDelta{Input: aws.String("{}")}}}},
		&types.ConverseStreamOutputMemberMessageStop{Value: types.MessageStopEvent{StopReason: "tool_use"}},
		&types.ConverseStreamOutputMemberMetadata{Value: types.ConverseStreamMetadataEvent{Usage: &types.TokenUsage{InputTokens: aws.Int32(4), OutputTokens: aws.Int32(3), TotalTokens: aws.Int32(7)}}},
	} {
		if !acc.AddChunk(*s.chunk(event)) {
			t.Fatalf("invalid event %T", event)
		}
	}
	if !s.finished || acc.Usage.TotalTokens != 7 || acc.Choices[0].FinishReason != "tool_calls" || acc.Choices[0].Message.ToolCalls[0].Function.Arguments != "{}" {
		t.Fatalf("completion %+v", acc.ChatCompletion)
	}
}

func TestConverseErrorsAndInterruptedGeneration(t *testing.T) {
	c := new(Connector)
	for _, err := range []error{&types.ThrottlingException{}, &types.ServiceUnavailableException{}, &types.InternalServerException{}} {
		var ce *inferencegw.ConnectorError
		if !errors.As(c.converseError(err), &ce) || !ce.Retryable || ce.RequestRejected {
			t.Fatalf("permanent %T", err)
		}
	}
	if !errors.Is(c.converseError(context.Canceled), context.Canceled) {
		t.Fatal("lost cancellation")
	}
	ch := make(chan inferencegw.OpenAIStreamResult, 1)
	ch <- inferencegw.OpenAIStreamResult{Chunk: &openai.ChatCompletionChunk{ID: "id", Choices: []openai.ChatCompletionChunkChoice{{Delta: openai.ChatCompletionChunkChoiceDelta{Content: "partial"}}}}}
	close(ch)
	if _, err := c.collectConverse(t.Context(), ch); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated stream: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.collectConverse(ctx, ch); !errors.Is(err, context.Canceled) {
		t.Fatalf("lost cancellation: %v", err)
	}
	var p openai.ChatCompletionNewParams
	if err := json.Unmarshal([]byte(`{"messages":[{"role":"user","content":"hi"}],"response_format":{"type":"json_schema","json_schema":{"name":"answer","schema":{"type":"object"}}}}`), &p); err != nil {
		t.Fatal(err)
	}
	if _, err := converseRequest(p); err == nil {
		t.Fatal("unsupported schema accepted")
	}
}

func TestConverseToolNumbers(t *testing.T) {
	var p openai.ChatCompletionNewParams
	if err := json.Unmarshal([]byte(`{"messages":[{"role":"assistant","tool_calls":[{"type":"function","id":"a","function":{"name":"read","arguments":"{\"ids\":[9007199254740993]}"}}]},{"role":"tool","tool_call_id":"a","content":"ok"}],"tools":[{"type":"function","function":{"name":"read","strict":true}}]}`), &p); err != nil {
		t.Fatal(err)
	}
	q, err := converseRequest(p)
	if err != nil {
		t.Fatal(err)
	}
	input := q.Messages[0].Content[0].(*types.ContentBlockMemberToolUse).Value.Input
	raw, err := input.MarshalSmithyDocument()
	if err != nil || !strings.Contains(string(raw), "[9007199254740993]") || !aws.ToBool(q.ToolConfig.Tools[0].(*types.ToolMemberToolSpec).Value.Strict) {
		t.Fatalf("tool spec/input %s %v", raw, err)
	}
}

func TestInterleavedConverseTools(t *testing.T) {
	var s converseState
	for _, idx := range []int32{1, 3} {
		s.chunk(&types.ConverseStreamOutputMemberContentBlockStart{Value: types.ContentBlockStartEvent{ContentBlockIndex: &idx, Start: &types.ContentBlockStartMemberToolUse{}}})
	}
	ch := s.chunk(&types.ConverseStreamOutputMemberContentBlockDelta{Value: types.ContentBlockDeltaEvent{ContentBlockIndex: aws.Int32(1), Delta: &types.ContentBlockDeltaMemberToolUse{Value: types.ToolUseBlockDelta{Input: aws.String("{}")}}}})
	if ch == nil || ch.Choices[0].Delta.ToolCalls[0].Index != 0 {
		t.Fatalf("wrong tool index %v", ch)
	}
}

func TestConverseOmitsDisabledToolStrictness(t *testing.T) {
	var p openai.ChatCompletionNewParams
	if err := json.Unmarshal([]byte(`{"model":"amazon.nova-micro-v1:0","messages":[{"role":"user","content":"hi"}],"tools":[{"type":"function","function":{"name":"read","strict":false}}]}`), &p); err != nil {
		t.Fatal(err)
	}
	q, err := converseRequest(p)
	if err != nil {
		t.Fatal(err)
	}
	if q.ToolConfig.Tools[0].(*types.ToolMemberToolSpec).Value.Strict != nil {
		t.Fatal("Nova rejects a disabled strict field")
	}
}
