package convert

import (
	"encoding/json"
	"testing"

	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"
	"github.com/runkora/kora/backend/internal/inferencegw"
)

func TestRequiredControlLoss(t *testing.T) {
	for _, raw := range []string{`{"store":true}`, `{"response_format":{"type":"json_object"}}`, `{"tools":[{"type":"function","function":{"name":"f"}}],"parallel_tool_calls":false}`} {
		var p openai.ChatCompletionNewParams
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			t.Fatal(err)
		}
		if err := CheckChat(t.Context(), inferencegw.ProviderBedrock, &p, true); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	for _, raw := range []string{`{"store":true}`, `{"text":{"format":{"type":"json_object"}}}`, `{"tools":[{"type":"namespace","name":"fs","tools":[{"type":"custom","name":"f"}]}],"tool_choice":"required"}`} {
		var p responses.ResponseNewParams
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			t.Fatal(err)
		}
		if err := CheckResponses(t.Context(), inferencegw.ProviderBedrock, &p, true); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}
