package vertexai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/responses"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

func TestGeminiUsesChatForBothBridges(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("unexpected %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chat","model":"gemini","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}]}`)
	}))
	defer srv.Close()
	client := openai.NewClient(option.WithBaseURL(srv.URL), option.WithAPIKey("test"))
	c := Connector{name: "vertexai:test", openaiClient: &client, logger: logging.NewLoggerWithOutput(io.Discard)}
	p := responses.ResponseNewParams{Model: "gemini"}
	p.Input.OfString = openai.String("hi")
	if r, err := c.Responses(t.Context(), p); err != nil || r.Response.Output[0].Content[0].Text != "hi" {
		t.Fatalf("Responses: %v %v", r, err)
	}
	m, err := c.AnthropicMessages(t.Context(), anthropic.MessageNewParams{Model: "gemini", Messages: []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock("hi"))}})
	if err != nil || m.Content[0].Text != "hi" {
		t.Fatalf("Messages: %v %v", m, err)
	}
}
