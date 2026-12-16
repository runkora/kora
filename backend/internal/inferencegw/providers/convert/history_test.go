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
