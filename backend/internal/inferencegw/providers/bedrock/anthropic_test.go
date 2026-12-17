package bedrock

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	anthropicOption "github.com/anthropics/anthropic-sdk-go/option"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// decodeParams decodes a Messages request body the way the gateway handler
// does, so the tests see the same params a client request produces.
func decodeParams(t *testing.T, body string) anthropic.MessageNewParams {
	t.Helper()
	var params anthropic.MessageNewParams
	if err := json.Unmarshal([]byte(body), &params); err != nil {
		t.Fatalf("decode params: %v", err)
	}
	return params
}

// thinkingJSON returns the thinking object of a marshalled request body.
func thinkingJSON(t *testing.T, body []byte) string {
	t.Helper()
	var req struct {
		Thinking json.RawMessage `json:"thinking"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("decode request body: %v", err)
	}
	return string(req.Thinking)
}

func TestBedrockThinkingDisplay(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		thinking string
		want     string
	}{
		{"adaptive updates is rewritten", `{"type":"adaptive","display":"updates"}`, `{"display":"summarized","type":"adaptive"}`},
		{"adaptive unknown value is rewritten", `{"type":"adaptive","display":"verbose"}`, `{"display":"summarized","type":"adaptive"}`},
		{"adaptive summarized is kept", `{"type":"adaptive","display":"summarized"}`, `{"display":"summarized","type":"adaptive"}`},
		{"adaptive omitted is kept", `{"type":"adaptive","display":"omitted"}`, `{"display":"omitted","type":"adaptive"}`},
		{"adaptive without display is kept", `{"type":"adaptive"}`, `{"type":"adaptive"}`},
		{"enabled updates is rewritten", `{"type":"enabled","budget_tokens":2048,"display":"updates"}`, `{"budget_tokens":2048,"display":"summarized","type":"enabled"}`},
		{"enabled unknown value is rewritten", `{"type":"enabled","budget_tokens":2048,"display":"verbose"}`, `{"budget_tokens":2048,"display":"summarized","type":"enabled"}`},
		{"enabled summarized is kept", `{"type":"enabled","budget_tokens":2048,"display":"summarized"}`, `{"budget_tokens":2048,"display":"summarized","type":"enabled"}`},
		{"enabled omitted is kept", `{"type":"enabled","budget_tokens":2048,"display":"omitted"}`, `{"budget_tokens":2048,"display":"omitted","type":"enabled"}`},
		{"enabled without display is kept", `{"type":"enabled","budget_tokens":2048}`, `{"budget_tokens":2048,"type":"enabled"}`},
		{"disabled is untouched", `{"type":"disabled"}`, `{"type":"disabled"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			params := decodeParams(t, `{"model":"claude","max_tokens":10,"messages":[{"role":"user","content":"hi"}],"thinking":`+tc.thinking+`}`)
			body, err := json.Marshal(bedrockThinkingDisplay(params))
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if got := thinkingJSON(t, body); got != tc.want {
				t.Errorf("thinking = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestBedrockThinkingDisplay_NoThinking(t *testing.T) {
	t.Parallel()
	params := decodeParams(t, `{"model":"claude","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`)
	body, err := json.Marshal(bedrockThinkingDisplay(params))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if got := thinkingJSON(t, body); got != "" {
		t.Errorf("thinking = %s, want absent", got)
	}
}

// The caller's params must survive the rewrite unchanged, so a request that
// fails over from Bedrock still reaches the next target as the client sent it.
func TestBedrockThinkingDisplay_LeavesCallerParams(t *testing.T) {
	t.Parallel()
	for _, thinking := range []string{
		`{"type":"adaptive","display":"updates"}`,
		`{"type":"enabled","budget_tokens":2048,"display":"updates"}`,
	} {
		t.Run(thinking, func(t *testing.T) {
			t.Parallel()
			params := decodeParams(t, `{"model":"claude","max_tokens":10,"messages":[{"role":"user","content":"hi"}],"thinking":`+thinking+`}`)
			before, err := json.Marshal(params)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}

			rewritten := bedrockThinkingDisplay(params)

			if params.Thinking.OfAdaptive != nil && rewritten.Thinking.OfAdaptive == params.Thinking.OfAdaptive {
				t.Error("rewrite shares the caller's adaptive thinking config")
			}
			if params.Thinking.OfEnabled != nil && rewritten.Thinking.OfEnabled == params.Thinking.OfEnabled {
				t.Error("rewrite shares the caller's enabled thinking config")
			}
			after, err := json.Marshal(params)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if string(before) != string(after) {
				t.Errorf("caller params changed:\nbefore %s\nafter  %s", before, after)
			}
		})
	}
}

// Both Messages paths must send the rewritten display to Bedrock, for
// adaptive and enabled thinking.
func TestAnthropicMessages_RewritesThinkingDisplay(t *testing.T) {
	t.Parallel()
	const prefix = `{"model":"anthropic.claude-sonnet-4-6","max_tokens":10,"messages":[{"role":"user","content":"hi"}],"thinking":`
	kinds := []struct {
		name     string
		thinking string
		want     string
		display  func(anthropic.MessageNewParams) string
	}{
		{
			name:     "adaptive",
			thinking: `{"type":"adaptive","display":"updates"}`,
			want:     `{"display":"summarized","type":"adaptive"}`,
			display:  func(p anthropic.MessageNewParams) string { return string(p.Thinking.OfAdaptive.Display) },
		},
		{
			name:     "enabled",
			thinking: `{"type":"enabled","budget_tokens":2048,"display":"updates"}`,
			want:     `{"budget_tokens":2048,"display":"summarized","type":"enabled"}`,
			display:  func(p anthropic.MessageNewParams) string { return string(p.Thinking.OfEnabled.Display) },
		},
	}

	for _, kind := range kinds {
		for _, stream := range []bool{false, true} {
			name := kind.name + "/non-streaming"
			if stream {
				name = kind.name + "/streaming"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				sent := make(chan []byte, 1)
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, _ := io.ReadAll(r.Body)
					sent <- body
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = w.Write([]byte(claudeSSE))
				}))
				defer srv.Close()

				client := anthropic.NewClient(anthropicOption.WithBaseURL(srv.URL), anthropicOption.WithAPIKey("k"), anthropicOption.WithMaxRetries(0))
				c := &Connector{anthropicClient: &client, logger: logging.NewLogger()}
				params := decodeParams(t, prefix+kind.thinking+`}`)

				if stream {
					ch, err := c.AnthropicMessagesStream(context.Background(), params)
					if err != nil {
						t.Fatalf("AnthropicMessagesStream: %v", err)
					}
					for ev := range ch {
						if ev.Err != nil {
							t.Fatalf("stream event error: %v", ev.Err)
						}
					}
				} else if _, err := c.AnthropicMessages(context.Background(), params); err != nil {
					t.Fatalf("AnthropicMessages: %v", err)
				}

				if got := thinkingJSON(t, <-sent); got != kind.want {
					t.Errorf("thinking sent to Bedrock = %s, want %s", got, kind.want)
				}
				if got := kind.display(params); got != "updates" {
					t.Errorf("caller display = %q, want updates", got)
				}
			})
		}
	}
}
