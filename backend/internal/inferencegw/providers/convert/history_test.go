package convert_test

import (
	"encoding/json"
	"errors"
	"testing"

	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"

	"github.com/runkora/kora/backend/internal/inferencegw"
	"github.com/runkora/kora/backend/internal/inferencegw/providers/convert"
)

func TestRejectUnpairedHistoryAcrossBridges(t *testing.T) {
	call := responses.ResponseInputItemParamOfFunctionCall("{}", "a", "lookup")
	result := functionCallOutput("a", "ok")
	for _, items := range [][]responses.ResponseInputItemUnionParam{{call}, {result}, {call, call, result}, {call, result, result}} {
		var p responses.ResponseNewParams
		p.Input.OfInputItemList = items
		if _, err := convert.ResponsesParamsToChatCompletionParams(p); err == nil {
			t.Error("invalid Chat history accepted")
		}
		if _, err := convert.ResponsesParamsToAnthropicParams(p); err == nil {
			t.Error("invalid Messages history accepted")
		}
	}
	var chat openai.ChatCompletionNewParams
	chat.Messages = []openai.ChatCompletionMessageParamUnion{openai.ToolMessage("unknown", "a")}
	if _, err := convert.OpenAIParamsToAnthropicParams(chat); err == nil {
		t.Error("unmatched Chat result accepted")
	}
}

func TestUnsupportedHistoryFailsBeforeDispatch(t *testing.T) {
	var p responses.ResponseNewParams
	if err := json.Unmarshal([]byte(`{"input":[{"type":"item_reference","id":"file_1"}]}`), &p); err != nil {
		t.Fatal(err)
	}
	err := convert.CheckResponses(t.Context(), inferencegw.ProviderBedrock, &p, true)
	if err == nil {
		t.Fatal("lost provider reference")
	}
	var ce *inferencegw.ConnectorError
	if !errors.As(err, &ce) || !ce.BeforeDispatch || ce.RequestRejected {
		t.Fatalf("expected target-specific refusal, got %v", err)
	}
}

func TestResponseHistoryValidation(t *testing.T) {
	call := responses.ResponseInputItemParamOfFunctionCall("{}", "a", "lookup")
	missing := responses.ResponseInputItemParamOfFunctionCallOutput(responses.ResponseFunctionCallOutputItemListParam{})
	missing.OfFunctionCallOutput.CallID = openai.String("a")
	image := responses.ResponseInputContentParamOfInputImage("auto")
	image.OfInputImage.ImageURL = openai.String("https://example.test/image")
	invalid := map[string]responses.ResponseInputParam{
		"assistant image":   {responses.ResponseInputItemParamOfMessage(responses.ResponseInputMessageContentListParam{image}, "assistant")},
		"empty result list": {call, missing},
		"premature result":  {functionCallOutput("a", "ok"), call},
	}
	for _, args := range []string{"", "null", "[]", "42", "{", "{} {}"} {
		invalid["arguments "+args] = responses.ResponseInputParam{responses.ResponseInputItemParamOfFunctionCall(args, "a", "lookup"), functionCallOutput("a", "ok")}
	}
	for name, items := range invalid {
		var p responses.ResponseNewParams
		p.Input.OfInputItemList = items
		if _, err := convert.ResponsesParamsToChatCompletionParams(p); convert.AsTranslationError(err) == nil {
			t.Errorf("Chat accepted %s", name)
		}
		if _, err := convert.ResponsesParamsToAnthropicParams(p); convert.AsTranslationError(err) == nil {
			t.Errorf("Messages accepted %s", name)
		}
	}
}

func TestParallelResultsWithReasoningHistory(t *testing.T) {
	const arguments = `{"id":9007199254740993}`
	var p responses.ResponseNewParams
	p.Input.OfInputItemList = responses.ResponseInputParam{
		responses.ResponseInputItemParamOfReasoning("reason", nil),
		responses.ResponseInputItemParamOfFunctionCall(arguments, "a", "lookup"),
		responses.ResponseInputItemParamOfFunctionCall("{}", "b", "list"),
		functionCallOutput("b", "ok"),
		functionCallOutput("a", ""),
	}
	for _, messages := range []bool{true, false} {
		if err := convert.CheckResponses(t.Context(), inferencegw.ProviderBedrock, &p, messages); err != nil {
			t.Fatal(err)
		}
	}
	chat, err := convert.ResponsesParamsToChatCompletionParams(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(chat.Messages) != 3 || chat.Messages[0].OfAssistant == nil || chat.Messages[1].OfTool == nil || chat.Messages[2].OfTool == nil {
		t.Fatal("expected the assistant calls and two results without a reasoning item")
	}
	calls := chat.Messages[0].OfAssistant.ToolCalls
	if len(calls) != 2 || calls[0].OfFunction == nil || calls[0].OfFunction.Function.Arguments != arguments {
		t.Fatal("lost parallel call arguments")
	}
	if chat.Messages[1].OfTool.ToolCallID != "b" || chat.Messages[2].OfTool.ToolCallID != "a" {
		t.Fatal("changed result order")
	}
	msg, err := convert.ResponsesParamsToAnthropicParams(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(msg.Messages) != 2 || len(msg.Messages[0].Content) != 2 || len(msg.Messages[1].Content) != 2 {
		t.Fatal("expected two calls and two results without a reasoning item")
	}
	if f := msg.Messages[1].Content[0].OfToolResult; f == nil || f.ToolUseID != "b" {
		t.Fatal("changed result order")
	}
}
