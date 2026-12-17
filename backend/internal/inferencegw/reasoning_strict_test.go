package inferencegw_test

import (
	"context"
	"encoding/json"
	"testing"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"

	"github.com/runkora/kora/backend/internal/inferencegw"
	"github.com/runkora/kora/backend/internal/inferencegw/providers/bridge"
)

// kimiTarget answers every Chat request with reasoning and a tool call.
type kimiTarget struct{}

func (kimiTarget) Name() inferencegw.ProviderName { return inferencegw.ProviderBedrock }

func (kimiTarget) ChatCompletion(context.Context, openai.ChatCompletionNewParams) (*inferencegw.OpenAIResult, error) {
	var c openai.ChatCompletion
	err := json.Unmarshal([]byte(`{"id":"c","model":"m","choices":[{"index":0,"finish_reason":"tool_calls","message":{"role":"assistant","content":"","reasoning_content":"plan","tool_calls":[{"id":"call_a","type":"function","function":{"name":"read","arguments":"{}"}}]}}],"usage":{"prompt_tokens":5,"completion_tokens":9,"total_tokens":14}}`), &c)
	return &inferencegw.OpenAIResult{Completion: &c}, err
}

func (kimiTarget) ChatCompletionStream(context.Context, openai.ChatCompletionNewParams) (<-chan inferencegw.OpenAIStreamResult, error) {
	return nil, nil
}

// The second strict turn carries the first turn's reasoning back. It is the
// gateway's own output. Strict mode drops it without a loss.
func TestStrictTurnCarriesSynthesisedReasoning(t *testing.T) {
	ctx := inferencegw.WithTranslationMode(t.Context(), "strict")
	var m anthropic.MessageNewParams
	if err := json.Unmarshal([]byte(`{"model":"m","max_tokens":64,"tools":[{"name":"read","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"Read it"}]}`), &m); err != nil {
		t.Fatal(err)
	}
	first, err := bridge.MessagesViaChat(ctx, kimiTarget{}, m)
	if err != nil {
		t.Fatal(err)
	}
	m.Messages = append(m.Messages, first.ToParam(), anthropic.NewUserMessage(anthropic.NewToolResultBlock("call_a", "ok", false)))
	if _, err := bridge.MessagesViaChat(ctx, kimiTarget{}, m); err != nil {
		t.Fatalf("Messages turn 2: %v", err)
	}

	var r responses.ResponseNewParams
	if err := json.Unmarshal([]byte(`{"model":"m","input":[{"type":"message","role":"user","content":"Read it"}],"tools":[{"type":"function","name":"read","parameters":{"type":"object"}}]}`), &r); err != nil {
		t.Fatal(err)
	}
	reply, err := bridge.ResponsesViaChat(ctx, kimiTarget{}, r)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range reply.Response.Output {
		var in responses.ResponseInputItemUnionParam
		if err := json.Unmarshal([]byte(item.RawJSON()), &in); err != nil {
			t.Fatal(err)
		}
		r.Input.OfInputItemList = append(r.Input.OfInputItemList, in)
	}
	result := responses.ResponseInputItemParamOfFunctionCallOutput("ok")
	result.OfFunctionCallOutput.CallID = openai.String("call_a")
	r.Input.OfInputItemList = append(r.Input.OfInputItemList, result)
	if _, err := bridge.ResponsesViaChat(ctx, kimiTarget{}, r); err != nil {
		t.Fatalf("Responses turn 2: %v", err)
	}
	if losses := inferencegw.TranslationLosses(ctx); len(losses) > 0 {
		t.Fatalf("losses %v", losses)
	}

	// Reasoning a client produced elsewhere still reports its loss.
	m.Messages[1].Content[0].OfThinking.Signature = "sig"
	if _, err := bridge.MessagesViaChat(ctx, kimiTarget{}, m); err == nil {
		t.Fatal("strict mode accepted signed thinking history")
	}
	r.Input.OfInputItemList[1].OfReasoning.ID = "rs_upstream"
	if _, err := bridge.ResponsesViaChat(ctx, kimiTarget{}, r); err == nil {
		t.Fatal("strict mode accepted a foreign reasoning item")
	}
}
