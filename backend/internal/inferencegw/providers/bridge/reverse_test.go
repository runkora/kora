package bridge

import (
	"encoding/json"
	"strings"
	"testing"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"

	"github.com/runkora/kora/backend/internal/inferencegw/providers/convert"
)

func TestClaudeCodeHistoryViaChat(t *testing.T) {
	var p anthropic.MessageNewParams
	err := json.Unmarshal([]byte(bridgeHistory), &p)
	if err != nil {
		t.Fatal(err)
	}
	// As in the Messages handler, retain the original JSON for an untyped input.
	p.Messages[2].Content[0].OfToolUse.Input = json.RawMessage(`{"id":9007199254740993}`)
	chat, err := messagesRequest(p)
	if err != nil {
		t.Fatal(err)
	}
	out, err := chatRequest(chat)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"context", "rules", "9007199254740993", "call_a", "found", "lookup", "high", "32000"} {
		if !strings.Contains(string(b), value) {
			t.Errorf("lost %q in %s", value, b)
		}
	}
}

func TestPairedChatCallNeedsObjectArguments(t *testing.T) {
	var p openai.ChatCompletionNewParams
	if err := json.Unmarshal([]byte(`{"messages":[{"role":"assistant","tool_calls":[{"id":"a","type":"function","function":{"name":"lookup","arguments":"{}"}}]},{"role":"tool","tool_call_id":"a","content":"ok"}]}`), &p); err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{"", "null", "not-json", "{", "[]", "{} {}"} {
		p.Messages[0].OfAssistant.ToolCalls[0].OfFunction.Function.Arguments = args
		if _, err := chatRequest(p); convert.AsTranslationError(err) == nil {
			t.Errorf("Responses accepted %q", args)
		}
		if _, err := convert.OpenAIParamsToAnthropicParams(p); convert.AsTranslationError(err) == nil {
			t.Errorf("Messages accepted %q", args)
		}
	}
}

func TestChatRequestRejectsUnpairedTool(t *testing.T) {
	var p openai.ChatCompletionNewParams
	if err := json.Unmarshal([]byte(`{"model":"m","messages":[{"role":"assistant","tool_calls":[{"type":"function","id":"a","function":{"name":"f","arguments":"{}"}}]}]}`), &p); err != nil {
		t.Fatal(err)
	}
	if _, err := chatRequest(p); convert.AsTranslationError(err) == nil {
		t.Fatalf("expected translation error, got %v", err)
	}
}

func TestMixedResponseParallelCallsAndUsage(t *testing.T) {
	var r responses.Response
	err := json.Unmarshal([]byte(bridgeReply), &r)
	if err != nil {
		t.Fatal(err)
	}
	c, err := responseChat(&r)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := chatMessage(&c)
	if err != nil {
		t.Fatal(err)
	}
	if len(msg.Content) != 3 || msg.Content[0].Text != "checking" || msg.Content[1].ID != "a" || msg.Content[2].ID != "b" || string(msg.Content[1].Input) != `{"key":9007199254740993}` {
		t.Fatalf("content %s", msg.RawJSON())
	}
	if msg.Usage.InputTokens != 5 || msg.Usage.CacheReadInputTokens != 10 || msg.Usage.OutputTokens != 7 {
		t.Fatalf("usage %v", msg.Usage)
	}
	var acc anthropic.Message
	s := messageStream{send: func(ev messageEvent) error { return acc.Accumulate(ev.Event) }}
	if err := s.start(&openai.ChatCompletionChunk{ID: "r", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	if err := s.text("checking"); err != nil {
		t.Fatal(err)
	}
	if err := s.finish(msg); err != nil {
		t.Fatal(err)
	}
	if len(acc.Content) != 3 || acc.Content[2].ID != "b" || acc.Usage.CacheReadInputTokens != 10 || acc.StopReason != "tool_use" {
		t.Fatalf("streamed message %+v", acc)
	}
}

func TestStructuredControlsAllDirections(t *testing.T) {
	var p anthropic.MessageNewParams
	if err := json.Unmarshal([]byte(`{"model":"m","max_tokens":512,"temperature":0,"messages":[{"role":"user","content":"ping"}],
 "tools":[{"name":"read","strict":true,"input_schema":{"type":"object","additionalProperties":false,"properties":{"key":{"type":"string"}},"required":["key"]}}],
 "tool_choice":{"type":"tool","name":"read","disable_parallel_tool_use":true},
 "output_config":{"effort":"high","format":{"type":"json_schema","schema":{"type":"object","properties":{"answer":{"type":"integer"}},"additionalProperties":false}}}}`), &p); err != nil {
		t.Fatal(err)
	}
	chat, err := messagesRequest(p)
	if err != nil {
		t.Fatal(err)
	}
	direct, err := messagesResponsesRequest(p)
	if err != nil {
		t.Fatal(err)
	}
	viaChat, err := chatRequest(chat)
	if err != nil {
		t.Fatal(err)
	}
	back, err := convert.ResponsesParamsToChatCompletionParams(direct)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []openai.ChatCompletionNewParams{chat, back} {
		if !c.ParallelToolCalls.Valid() || c.ParallelToolCalls.Value || c.ToolChoice.OfFunctionToolChoice.Function.Name != "read" || !c.Tools[0].GetFunction().Strict.Value || c.ResponseFormat.OfJSONSchema == nil || c.ReasoningEffort != "high" {
			t.Fatalf("chat controls lost: %+v", c)
		}
	}
	for _, q := range []responses.ResponseNewParams{direct, viaChat} {
		b, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{`"parallel_tool_calls":false`, `"store":false`, `"temperature":0`, `"strict":true`, `"additionalProperties":false`, `"answer"`, `"max_output_tokens":512`, `"effort":"high"`} {
			if !strings.Contains(string(b), k) {
				t.Errorf("missing %s in %s", k, b)
			}
		}
	}
	a, err := convert.OpenAIParamsToAnthropicParams(chat)
	if err != nil {
		t.Fatal(err)
	}
	b, err := convert.ResponsesParamsToAnthropicParams(direct)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []anthropic.MessageNewParams{a, b} {
		if !m.ToolChoice.OfTool.DisableParallelToolUse.Value || !m.Tools[0].OfTool.Strict.Value || m.OutputConfig.Format.Schema == nil || m.OutputConfig.Effort != "high" {
			t.Fatalf("Messages controls lost: %+v", m)
		}
	}
}

func TestDirectMessagesImageToolHistory(t *testing.T) {
	var p anthropic.MessageNewParams
	if err := json.Unmarshal([]byte(`{"model":"m","max_tokens":64,"messages":[
 {"role":"user","content":"ping"},
 {"role":"assistant","content":[{"type":"tool_use","name":"view","id":"abc","input":{}}]},
 {"role":"user","content":[{"type":"tool_result","tool_use_id":"abc","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AAAA"}}]},{"type":"text","text":"describe"}]}]}`), &p); err != nil {
		t.Fatal(err)
	}
	if _, err := messagesRequest(p); convert.AsTranslationError(err) == nil {
		t.Fatal("Chat should reject a non-text tool result")
	}
	q, err := messagesResponsesRequest(p)
	if err != nil {
		t.Fatal(err)
	}
	items := q.Input.OfInputItemList
	if len(items) != 4 || items[1].OfFunctionCall.CallID != "abc" || items[2].OfFunctionCallOutput.CallID.Value != "abc" || items[3].OfMessage.Content.OfString.Value != "describe" {
		t.Fatalf("bad history: %+v", items)
	}
	b, err := json.Marshal(q)
	if err != nil || !strings.Contains(string(b), "data:image/png;base64,AAAA") {
		t.Fatalf("lost image: %s %v", b, err)
	}
}

func TestDirectMessagesStreamSparseTerminal(t *testing.T) {
	for _, delta := range []bool{false, true} {
		testSparseTerminal(t, delta)
	}
}
func testSparseTerminal(t *testing.T, delta bool) {
	var acc anthropic.Message
	s := responseMessageStream{messageStream: messageStream{send: func(v messageEvent) error { return acc.Accumulate(v.Event) }}}
	events := []string{
		`{"type":"response.created","response":{"id":"r","model":"m"}}`,
		`{"type":"response.output_text.delta","delta":"checking"}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","content":[{"type":"output_text","text":"checking"}]}}`,
		`{"type":"response.output_item.done","output_index":1,"item":{"type":"function_call","call_id":"a","name":"read","status":"completed","arguments":"{\"id\":9007199254740993}"}}`,
		`{"type":"response.output_item.done","output_index":2,"item":{"type":"function_call","call_id":"b","name":"read","status":"completed","arguments":"{}"}}`,
		`{"type":"response.completed","response":{"id":"r","model":"m","status":"completed","output":[],"usage":{"input_tokens":11,"output_tokens":5,"input_tokens_details":{"cached_tokens":4}}}}`,
	}
	if !delta {
		events = append(events[:1], events[2:]...)
	}
	for i, raw := range events {
		var ev responses.ResponseStreamEventUnion
		if err := json.Unmarshal([]byte(raw), &ev); err != nil {
			t.Fatal(err)
		}
		done, err := s.next(&ev)
		if err != nil || done != (i == len(events)-1) {
			t.Fatalf("event %d: done=%v, %v", i, done, err)
		}
	}
	if len(acc.Content) != 3 || acc.Content[0].Text != "checking" || acc.Content[1].ID != "a" || string(acc.Content[1].Input) != `{"id":9007199254740993}` || acc.Content[2].ID != "b" || acc.StopReason != "tool_use" || acc.Usage.InputTokens != 7 || acc.Usage.CacheReadInputTokens != 4 {
		t.Fatalf("unexpected output: %s", acc.RawJSON())
	}
}

func TestResponseRefusalAndTruncation(t *testing.T) {
	var r responses.Response
	if err := json.Unmarshal([]byte(`{"id":"r","status":"incomplete","incomplete_details":{"reason":"content_filter"},"output":[{"type":"message","content":[{"type":"refusal","refusal":"declined"}]}],"usage":{"output_tokens":9,"output_tokens_details":{"reasoning_tokens":7}}}`), &r); err != nil {
		t.Fatal(err)
	}
	c, err := responseChat(&r)
	if err != nil || c.Choices[0].Message.Refusal != "declined" || c.Choices[0].FinishReason != "content_filter" || c.Usage.CompletionTokensDetails.ReasoningTokens != 7 {
		t.Fatalf("chat refusal: %+v %v", c, err)
	}
	m, err := responseMessage(&r)
	if err != nil || m.Content[0].Text != "declined" || m.StopReason != "refusal" {
		t.Fatalf("message refusal: %s %v", m.RawJSON(), err)
	}
}

func TestUnsupportedControlsAndHistory(t *testing.T) {
	for _, raw := range []string{
		`{"messages":[{"role":"user","content":"ping"}],"stop":"END"}`,
		`{"messages":[{"role":"user","content":"ping"}],"n":2}`,
		`{"messages":[{"role":"tool","tool_call_id":"missing","content":"ok"}]}`,
		`{"messages":[{"role":"assistant","function_call":{"name":"legacy","arguments":"{}"}}]}`,
	} {
		var p openai.ChatCompletionNewParams
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			t.Fatal(err)
		}
		if _, err := chatRequest(p); convert.AsTranslationError(err) == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestIncompleteResponseOmitsPartialCalls(t *testing.T) {
	var r responses.Response
	if err := json.Unmarshal([]byte(`{"status":"incomplete","output":[{"type":"function_call","name":"read","call_id":"a","arguments":"{","status":"incomplete"}]}`), &r); err != nil {
		t.Fatal(err)
	}
	got, err := responseChat(&r)
	if err != nil || len(got.Choices[0].Message.ToolCalls) > 0 || got.Choices[0].FinishReason != "length" {
		t.Fatalf("partial call: %v %v", got, err)
	}
}

func TestRestorePartialOutput(t *testing.T) {
	r := responses.Response{Output: []responses.ResponseOutputItemUnion{{Type: "message"}}}
	items := completedItems{0: {Type: "message"}, 1: {Type: "function_call", CallID: "call"}}
	items.restore(&r)
	if len(r.Output) != 2 || r.Output[1].CallID != "call" {
		t.Fatalf("partial snapshot: %v", r.Output)
	}
}
