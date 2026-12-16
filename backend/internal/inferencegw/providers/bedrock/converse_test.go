package bedrock

import (
	"encoding/json"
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
	if converseLimit(p.Model, 64) != 64 || converseLimit("eu.amazon.nova-2-lite-v1:0", 32000) != 32000 {
		t.Fatal("unrelated limit changed")
	}
}

func TestConverseStreamMapsToolAndUsage(t *testing.T) {
	s := converseState{id: "abc", model: "nova", toolIndex: -1}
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
