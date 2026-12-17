package compatible

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	anthropic "github.com/anthropics/anthropic-sdk-go"

	"github.com/runkora/kora/backend/internal/inferencegw"
	ip "github.com/runkora/kora/backend/internal/platform/inferenceproviders/v1alpha1"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const chatSSE = `data: {"id":"c","model":"m","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"pong"}}]}

data: {"id":"c","model":"m","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}

data: {"id":"c","model":"m","object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}

data: [DONE]

`

var responsesSSE = "event: response.created\ndata: " + `{"type":"response.created","response":{"id":"r1","model":"m","status":"in_progress"}}` + "\n\nevent: response.output_text.delta\ndata: " + `{"type":"response.output_text.delta","delta":"pong"}` + "\n\nevent: response.completed\ndata: " + `{"type":"response.completed","response":` + strings.ReplaceAll(response, "\n", "") + "}\n\n"

func matrixConnector(t *testing.T, api ip.API, stream string) *Connector {
	t.Helper()
	path := map[ip.API]string{ip.APIChatCompletions: "/v1/chat/completions", ip.APIMessages: "/v1/messages", ip.APIResponses: "/v1/responses"}[api]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.URL.Path != path || !strings.Contains(string(body), "ping") {
			t.Errorf("wrong dispatch %s %s", r.URL.Path, body)
		}
		var req struct{ Stream bool }
		if err := json.Unmarshal(body, &req); err != nil {
			t.Error(err)
		}
		if req.Stream || api == ip.APIMessages {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, stream)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if api == ip.APIResponses {
			_, _ = io.WriteString(w, response)
		} else {
			_, _ = io.WriteString(w, chatCompletion)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := New(Config{BaseURL: srv.URL + "/v1", APIKey: "test", APIs: []ip.API{api}}, "compatible:test", logging.NewLoggerWithOutput(io.Discard))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestTextProtocolMatrix(t *testing.T) {
	for api, stream := range map[ip.API]string{ip.APIMessages: messageStream, ip.APIChatCompletions: chatSSE, ip.APIResponses: responsesSSE} {
		t.Run(string(api), func(t *testing.T) {
			c := matrixConnector(t, api, stream)
			if len(c.Describe("m").Dialects) != 3 {
				t.Fatal("missing dialect")
			}
			ctx := t.Context()
			if r, err := c.ChatCompletion(ctx, chatParams()); err != nil || r.Completion.Choices[0].Message.Content != "pong" {
				t.Fatalf("chat: %v, %v", r, err)
			}
			if r, err := c.Responses(ctx, responsesParams()); err != nil || r.Response.OutputText() != "pong" {
				t.Fatalf("responses: %v, %v", r, err)
			}
			if r, err := c.AnthropicMessages(ctx, messageParams()); err != nil || r.Content[0].Text != "pong" {
				t.Fatalf("messages: %v, %v", r, err)
			}
			t.Run("messages stream", func(t *testing.T) { checkMessageStream(t, c) })
			t.Run("chat stream", func(t *testing.T) { checkChatStream(t, c) })
			t.Run("responses stream", func(t *testing.T) { checkResponsesStream(t, c) })
		})
	}
}

func checkMessageStream(t *testing.T, c *Connector) {
	ch, err := c.AnthropicMessagesStream(t.Context(), messageParams())
	if err != nil {
		t.Fatal(err)
	}
	var msg anthropic.Message
	var last string
	for v := range ch {
		if v.Err != nil {
			t.Fatal(v.Err)
		}
		if err := msg.Accumulate(v.Event); err != nil {
			t.Fatal(err)
		}
		last = v.Event.Type
	}
	if last != "message_stop" || msg.Usage.InputTokens != 3 || msg.Usage.OutputTokens != 1 || msg.Content[0].Text != "pong" {
		t.Fatalf("message %v", msg)
	}
}
func checkChatStream(t *testing.T, c *Connector) {
	ch, err := c.ChatCompletionStream(t.Context(), chatParams())
	if err != nil {
		t.Fatal(err)
	}
	var text, finish string
	var tokens int64
	for v := range ch {
		if v.Err != nil {
			t.Fatal(v.Err)
		}
		for _, choice := range v.Chunk.Choices {
			text += choice.Delta.Content
			finish = choice.FinishReason
		}
		tokens += v.Chunk.Usage.TotalTokens
	}
	if text != "pong" || finish != "stop" || tokens != 4 {
		t.Fatalf("chat %q %s %d", text, finish, tokens)
	}
}
func checkResponsesStream(t *testing.T, c *Connector) {
	ch, err := c.ResponsesStream(t.Context(), responsesParams())
	if err != nil {
		t.Fatal(err)
	}
	var text string
	var last inferencegw.ResponsesStreamResult
	for v := range ch {
		if v.Err != nil {
			t.Fatal(v.Err)
		}
		if v.Event.Type == "response.output_text.delta" {
			if v.Event.Delta != "" {
				text += v.Event.Delta
			} else {
				text += v.Event.Text
			}
		}
		last = v
	}
	if text != "pong" || last.Event.Type != "response.completed" || last.Event.Response.Usage.TotalTokens != 4 {
		t.Fatalf("response %q %s %d", text, last.Event.Type, last.Event.Response.Usage.TotalTokens)
	}
}

func TestTruncatedBridgeStream(t *testing.T) {
	for api, stream := range map[ip.API]string{ip.APIMessages: messageStream, ip.APIChatCompletions: chatSSE, ip.APIResponses: responsesSSE} {
		t.Run(string(api), func(t *testing.T) {
			first, _, _ := strings.Cut(stream, "\n\n")
			c := matrixConnector(t, api, first+"\n\n")
			var last error
			if api == ip.APIResponses {
				ch, err := c.ChatCompletionStream(t.Context(), chatParams())
				if err != nil {
					t.Fatal(err)
				}
				for v := range ch {
					last = v.Err
				}
			} else {
				ch, err := c.ResponsesStream(t.Context(), responsesParams())
				if err != nil {
					t.Fatal(err)
				}
				for v := range ch {
					last = v.Err
				}
			}
			if !errors.Is(last, io.ErrUnexpectedEOF) {
				t.Errorf("expected unexpected EOF, got %v", last)
			}
		})
	}
}
