package bridge

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/responses"

	"github.com/runkora/kora/backend/internal/inferencegw"
	"github.com/runkora/kora/backend/internal/inferencegw/providers/convert"
)

// chatFixture replays a recorded Chat reply and its stream as Kimi K3.1 shapes them.
type chatFixture struct {
	reply  string
	chunks []string
}

func (chatFixture) Name() inferencegw.ProviderName { return inferencegw.ProviderBedrock }

func (f chatFixture) ChatCompletion(context.Context, openai.ChatCompletionNewParams) (*inferencegw.OpenAIResult, error) {
	var c openai.ChatCompletion
	err := json.Unmarshal([]byte(f.reply), &c)
	return &inferencegw.OpenAIResult{Completion: &c}, err
}

func (f chatFixture) ChatCompletionStream(context.Context, openai.ChatCompletionNewParams) (<-chan inferencegw.OpenAIStreamResult, error) {
	ch := make(chan inferencegw.OpenAIStreamResult, len(f.chunks))
	for _, raw := range f.chunks {
		var c openai.ChatCompletionChunk
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			return nil, err
		}
		ch <- inferencegw.OpenAIStreamResult{Chunk: &c}
	}
	close(ch)
	return ch, nil
}

const reasoningUsage = `"usage":{"prompt_tokens":5,"completion_tokens":9,"total_tokens":14,"completion_tokens_details":{"reasoning_tokens":4}}`

var reasoningCases = []struct {
	name  string
	chat  chatFixture
	types []string
}{
	{"text", chatFixture{
		reply: `{"id":"c","model":"m","choices":[{"index":0,"finish_reason":"stop","message":{"role":"assistant","content":"391","reasoning_content":"17*23 is 391"}}],` + reasoningUsage + `}`,
		chunks: []string{
			`{"id":"c","model":"m","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"17*23 "}}]}`,
			`{"id":"c","model":"m","choices":[{"index":0,"delta":{"reasoning_content":"is 391"}}]}`,
			`{"id":"c","model":"m","choices":[{"index":0,"delta":{"content":"391"}}]}`,
			`{"id":"c","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			`{"id":"c","model":"m","choices":[],` + reasoningUsage + `}`,
		},
	}, []string{"thinking", "text"}},
	{"tool call", chatFixture{
		reply: `{"id":"c","model":"m","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":"","reasoning_content":"17*23 is 391","tool_calls":[{"id":"call_a","type":"function","function":{"name":"read","arguments":"{}"}}]}}],` + reasoningUsage + `}`,
		chunks: []string{
			`{"id":"c","model":"m","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"17*23 is 391"}}]}`,
			`{"id":"c","model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"read","arguments":"{}"}}]}}]}`,
			`{"id":"c","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"id":"c","model":"m","choices":[],` + reasoningUsage + `}`,
		},
	}, []string{"thinking", "tool_use"}},
}

func reasoningParams(t *testing.T) anthropic.MessageNewParams {
	var p anthropic.MessageNewParams
	if err := json.Unmarshal([]byte(`{"model":"m","max_tokens":64,"tools":[{"name":"read","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"What is 17*23?"}]}`), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestChatReasoningBecomesThinking(t *testing.T) {
	for _, tc := range reasoningCases {
		t.Run(tc.name, func(t *testing.T) {
			buffered, err := MessagesViaChat(t.Context(), tc.chat, reasoningParams(t))
			if err != nil {
				t.Fatal(err)
			}
			events, err := MessagesStreamViaChat(t.Context(), tc.chat, reasoningParams(t))
			if err != nil {
				t.Fatal(err)
			}
			var streamed anthropic.Message
			for ev := range events {
				if ev.Err != nil {
					t.Fatal(ev.Err)
				}
				if err := streamed.Accumulate(ev.Event); err != nil {
					t.Fatal(err)
				}
			}
			for _, msg := range []*anthropic.Message{buffered, &streamed} {
				var types []string
				for _, b := range msg.Content {
					types = append(types, b.Type)
				}
				if !slices.Equal(types, tc.types) || msg.Content[0].Thinking != "17*23 is 391" || msg.Content[0].Signature != "" || msg.Usage.OutputTokens != 9 {
					t.Fatalf("content %s", msg.RawJSON())
				}
			}
		})
	}
}

// A synthesised thinking block has no Anthropic signature. Chat has no
// reasoning input, so the bridge drops it from history under thinking_history.
func TestSynthesisedThinkingHistoryViaChat(t *testing.T) {
	reply, err := MessagesViaChat(t.Context(), reasoningCases[1].chat, reasoningParams(t))
	if err != nil {
		t.Fatal(err)
	}
	p := reasoningParams(t)
	p.Messages = append(p.Messages, reply.ToParam(), anthropic.NewUserMessage(anthropic.NewToolResultBlock("call_a", "ok", false)))
	if err := convert.CheckMessages(t.Context(), inferencegw.ProviderBedrock, &p); err != nil {
		t.Fatal(err)
	}
	q, err := messagesRequest(p)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(q.Messages)
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Messages) != 3 || strings.Contains(string(b), "17*23 is 391") || q.Messages[1].OfAssistant.ToolCalls[0].OfFunction.ID != "call_a" {
		t.Fatalf("history %s", b)
	}
}

func reasoningResponsesParams(t *testing.T) responses.ResponseNewParams {
	var p responses.ResponseNewParams
	if err := json.Unmarshal([]byte(`{"model":"m","input":"What is 17*23?","tools":[{"type":"function","name":"read","parameters":{"type":"object"}}]}`), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestChatReasoningBecomesReasoningItem(t *testing.T) {
	for _, tc := range reasoningCases {
		t.Run(tc.name, func(t *testing.T) {
			want := []string{"reasoning", "message"}
			if tc.types[1] == "tool_use" {
				want = append(want, "function_call")
			}
			buffered, err := ResponsesViaChat(t.Context(), tc.chat, reasoningResponsesParams(t))
			if err != nil {
				t.Fatal(err)
			}
			events, err := ResponsesStreamViaChat(t.Context(), tc.chat, reasoningResponsesParams(t))
			if err != nil {
				t.Fatal(err)
			}
			var streamed *responses.Response
			var added, done []string
			var deltas strings.Builder
			for ev := range events {
				if ev.Err != nil {
					t.Fatal(ev.Err)
				}
				switch e := ev.Event; e.Type {
				case "response.output_item.added":
					if e.OutputIndex != int64(len(added)) {
						t.Fatalf("%s added at %d", e.Item.Type, e.OutputIndex)
					}
					added = append(added, e.Item.Type)
				case "response.output_item.done":
					if e.OutputIndex != int64(len(done)) || len(done) == len(added) {
						t.Fatalf("%s done at %d", e.Item.Type, e.OutputIndex)
					}
					done = append(done, e.Item.Type)
				case "response.reasoning_text.done":
					if e.Text != "17*23 is 391" || len(done) != 0 {
						t.Fatalf("reasoning done %s", e.RawJSON())
					}
				case "response.reasoning_text.delta":
					if !strings.Contains(e.RawJSON(), `"output_index":0`) {
						t.Fatalf("delta %s", e.RawJSON())
					}
					deltas.WriteString(e.Delta)
				case "response.completed":
					streamed = &e.Response
				}
			}
			if !slices.Equal(added, want) || !slices.Equal(done, want) || deltas.String() != "17*23 is 391" || streamed == nil {
				t.Fatalf("added %v, deltas %q", added, deltas.String())
			}
			for _, r := range []*responses.Response{buffered.Response, streamed} {
				var types []string
				for _, item := range r.Output {
					types = append(types, item.Type)
				}
				if !slices.Equal(types, want) || r.Output[0].Content[0].Type != "reasoning_text" || r.Output[0].Content[0].Text != "17*23 is 391" || r.Usage.OutputTokensDetails.ReasoningTokens != 4 {
					t.Fatalf("output %v", r.Output)
				}
			}
		})
	}
}

// A reasoning item from a Chat target returns as input. Chat has no reasoning
// input, so the bridge drops it under reasoning_history.
func TestReasoningItemHistoryViaChat(t *testing.T) {
	reply, err := ResponsesViaChat(t.Context(), reasoningCases[1].chat, reasoningResponsesParams(t))
	if err != nil {
		t.Fatal(err)
	}
	p := reasoningResponsesParams(t)
	p.Input.OfString = param.Opt[string]{}
	p.Input.OfInputItemList = responses.ResponseInputParam{responses.ResponseInputItemParamOfMessage("What is 17*23?", "user")}
	for _, item := range reply.Response.Output {
		if item.Type == "message" {
			continue
		}
		var in responses.ResponseInputItemUnionParam
		if err := json.Unmarshal([]byte(item.RawJSON()), &in); err != nil {
			t.Fatal(err)
		}
		p.Input.OfInputItemList = append(p.Input.OfInputItemList, in)
	}
	result := responses.ResponseInputItemParamOfFunctionCallOutput("ok")
	result.OfFunctionCallOutput.CallID = openai.String("call_a")
	p.Input.OfInputItemList = append(p.Input.OfInputItemList, result)
	if p.Input.OfInputItemList[1].OfReasoning == nil {
		t.Fatal("reasoning item did not decode as input")
	}
	if err := convert.CheckResponses(t.Context(), inferencegw.ProviderBedrock, &p, false); err != nil {
		t.Fatal(err)
	}
	q, err := convert.ResponsesParamsToChatCompletionParams(p)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(q.Messages)
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Messages) != 3 || strings.Contains(string(b), "17*23 is 391") {
		t.Fatalf("history %s", b)
	}
}
