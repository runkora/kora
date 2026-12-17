package inferencegw_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"

	"github.com/runkora/kora/backend/internal/inferencegw"
	"github.com/runkora/kora/backend/internal/inferencegw/providers/convert"
)

// Some Claude models reject output_config.effort. The Messages bridge never sends it.
func TestMessagesBridgeDropsEffort(t *testing.T) {
	inputs := []struct {
		name    string
		request func(effort string) string
		convert func(context.Context, string) (anthropic.MessageNewParams, error)
	}{
		{"chat", chatRequest, chatToMessages},
		{"responses", responsesRequest, responsesToMessages},
	}
	for _, in := range inputs {
		for _, mode := range []string{"compatible", "strict", "best_effort"} {
			for _, effort := range []string{"high", "none", ""} {
				lost := effort == "high"
				t.Run(in.name+"/"+mode+"/"+effort, func(t *testing.T) {
					ctx := inferencegw.WithTranslationMode(t.Context(), mode)
					p, err := in.convert(ctx, in.request(effort))
					if lost && mode == "strict" {
						if ce, ok := errors.AsType[*inferencegw.ConnectorError](err); !ok || ce.HTTPStatus != http.StatusBadRequest {
							t.Fatalf("err = %v, want a 400 refusal", err)
						}
						return
					}
					if err != nil {
						t.Fatal(err)
					}
					if got := slices.Contains(inferencegw.TranslationLosses(ctx), "reasoning_effort"); got != lost {
						t.Errorf("reasoning_effort reported = %v, want %v", got, lost)
					}
					body, err := json.Marshal(p)
					if err != nil {
						t.Fatal(err)
					}
					if strings.Contains(string(body), `"effort"`) {
						t.Errorf("Messages request carries effort: %s", body)
					}
				})
			}
		}
	}
}

func chatToMessages(ctx context.Context, raw string) (anthropic.MessageNewParams, error) {
	var p openai.ChatCompletionNewParams
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return anthropic.MessageNewParams{}, err
	}
	if err := convert.CheckChat(ctx, inferencegw.ProviderBedrock, &p, false); err != nil {
		return anthropic.MessageNewParams{}, err
	}
	return convert.OpenAIParamsToAnthropicParams(p)
}

func responsesToMessages(ctx context.Context, raw string) (anthropic.MessageNewParams, error) {
	var p responses.ResponseNewParams
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return anthropic.MessageNewParams{}, err
	}
	if err := convert.CheckResponses(ctx, inferencegw.ProviderBedrock, &p, true); err != nil {
		return anthropic.MessageNewParams{}, err
	}
	return convert.ResponsesParamsToAnthropicParams(p)
}

func chatRequest(effort string) string {
	if effort == "" {
		return `{"model":"m","messages":[{"role":"user","content":"hi"}]}`
	}
	return `{"model":"m","reasoning_effort":"` + effort + `","messages":[{"role":"user","content":"hi"}]}`
}

func responsesRequest(effort string) string {
	if effort == "" {
		return `{"model":"m","input":"hi"}`
	}
	return `{"model":"m","reasoning":{"effort":"` + effort + `"},"input":"hi"}`
}
