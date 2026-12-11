package bedrock

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	openai "github.com/openai/openai-go/v3"
	openaiopt "github.com/openai/openai-go/v3/option"

	"github.com/runkora/kora/backend/internal/inferencegw"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const (
	glmModel  = "us.zai.glm-5.3"
	kimiModel = "global.moonshotai.kimi-k3.1"
)

type recorded struct {
	Method string
	Path   string
	Body   map[string]any
	Ctx    context.Context
}

type fakeRuntime struct {
	srv  *httptest.Server
	mu   sync.Mutex
	seen []recorded
}

type respondFunc func(w http.ResponseWriter, req recorded)

func newFakeRuntime(t *testing.T, respond respondFunc) *fakeRuntime {
	t.Helper()
	f := &fakeRuntime{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		req := recorded{Method: r.Method, Path: r.URL.Path, Ctx: r.Context()}
		_ = json.Unmarshal(raw, &req.Body)
		f.mu.Lock()
		f.seen = append(f.seen, req)
		f.mu.Unlock()
		respond(w, req)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeRuntime) requests() []recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recorded(nil), f.seen...)
}

func (f *fakeRuntime) connector() *Connector {
	installBridgeResolver()
	client := openai.NewClient(openaiopt.WithBaseURL(f.srv.URL+"/openai/v1"), openaiopt.WithAPIKey("k"), openaiopt.WithMaxRetries(0))
	return &Connector{
		openaiClient:   &client,
		logger:         logging.NewLoggerWithOutput(io.Discard),
		cacheKeySecret: []byte(testSecret),
	}
}

const testSecret = "bridge-test-secret"

func sseResponder(events ...string) respondFunc {
	return func(w http.ResponseWriter, _ recorded) {
		writeSSE(w, events)
	}
}

func writeSSE(w http.ResponseWriter, events []string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, e := range events {
		fmt.Fprintf(w, "data: %s\n\n", e)
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
}

func statusResponder(status int, body string) respondFunc {
	return func(w http.ResponseWriter, _ recorded) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}
}

const runtimeModel = "us.zai.glm-5.3"

func createdEvent() string {
	return `{"type":"response.created","sequence_number":0,"response":{"id":"resp_1","object":"response","created_at":1764000000,"status":"in_progress","model":"` + runtimeModel + `","output":[]}}`
}

func terminalEvent(kind, items string) string {
	return fmt.Sprintf(`{"type":"response.%s","sequence_number":99,"response":{"id":"resp_1","object":"response","created_at":1764000000,"status":%q,"model":%q,"output":[%s],"usage":{"input_tokens":100,"input_tokens_details":{"cached_tokens":40,"cache_write_tokens":10},"output_tokens":5,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":105}}}`,
		kind, kind, runtimeModel, items)
}

func textEvents(text string) []string {
	return []string{
		createdEvent(),
		`{"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"id":"msg_1","type":"message","status":"in_progress","role":"assistant","content":[]}}`,
		`{"type":"response.content_part.added","sequence_number":2,"output_index":0,"content_index":0,"item_id":"msg_1","part":{"type":"output_text","text":"","annotations":[]}}`,
		fmt.Sprintf(`{"type":"response.output_text.delta","sequence_number":3,"output_index":0,"content_index":0,"item_id":"msg_1","delta":%q}`, text),
		fmt.Sprintf(`{"type":"response.output_text.done","sequence_number":4,"output_index":0,"content_index":0,"item_id":"msg_1","text":%q}`, text),
		fmt.Sprintf(`{"type":"response.content_part.done","sequence_number":5,"output_index":0,"content_index":0,"item_id":"msg_1","part":{"type":"output_text","text":%q,"annotations":[]}}`, text),
		fmt.Sprintf(`{"type":"response.output_item.done","sequence_number":6,"output_index":0,"item":{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":%q,"annotations":[]}]}}`, text),
		terminalEvent("completed", fmt.Sprintf(`{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":%q,"annotations":[]}]}`, text)),
	}
}

func toolCallEvents(name string) []string {
	item := fmt.Sprintf(`{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":%q,"arguments":"{\"n\":1}"}`, name)
	return []string{
		createdEvent(),
		fmt.Sprintf(`{"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"id":"fc_1","type":"function_call","status":"in_progress","call_id":"call_1","name":%q,"arguments":""}}`, name),
		`{"type":"response.function_call_arguments.delta","sequence_number":2,"output_index":0,"item_id":"fc_1","delta":"{\"n\":1}"}`,
		`{"type":"response.function_call_arguments.done","sequence_number":3,"output_index":0,"item_id":"fc_1","arguments":"{\"n\":1}"}`,
		`{"type":"response.output_item.done","sequence_number":4,"output_index":0,"item":` + item + `}`,
		terminalEvent("completed", item),
	}
}

func toolNameFromRequest(req recorded) string {
	tools, _ := req.Body["tools"].([]any)
	if len(tools) == 0 {
		return ""
	}
	tool, _ := tools[0].(map[string]any)
	name, _ := tool["name"].(string)
	return name
}

func messagesBody(model, toolName string) string {
	return fmt.Sprintf(`{
  "model": %q, "max_tokens": 200000, "thinking": {"type": "disabled"},
  "system": [
    {"type": "text", "text": "x-anthropic-billing-header: cc_version=2.1.140.abc; cch=00000;"},
    {"type": "text", "text": "You are Claude Code.", "cache_control": {"type": "ephemeral"}}
  ],
  "metadata": {"user_id": "user_abc_account__session_123"},
  "tool_choice": {"type": "tool", "name": %q},
  "tools": [{"name": %q, "description": "d", "input_schema": {"type": "object"}}],
  "messages": [
    {"role": "user", "content": [{"type": "text", "text": "go", "cache_control": {"type": "ephemeral"}}]},
    {"role": "assistant", "content": [{"type": "tool_use", "id": "toolu_01", "name": %q, "input": {"n": 1}}]},
    {"role": "user", "content": [{"type": "tool_result", "tool_use_id": "toolu_01", "content": [
      {"type": "text", "text": "shot"},
      {"type": "image", "source": {"type": "base64", "media_type": "image/png", "data": "iVBORw0KGgo="}}]}]}
  ]
}`, model, toolName, toolName, toolName)
}

func messagesParams(t *testing.T, model, toolName string) anthropic.MessageNewParams {
	t.Helper()
	var p anthropic.MessageNewParams
	if err := p.UnmarshalJSON([]byte(messagesBody(model, toolName))); err != nil {
		t.Fatalf("decode params: %v", err)
	}
	return p
}

func collect(ch <-chan inferencegw.AnthropicStreamEvent) ([]anthropic.MessageStreamEventUnion, error) {
	var events []anthropic.MessageStreamEventUnion
	var err error
	for ev := range ch {
		if ev.Err != nil && err == nil {
			err = ev.Err
			continue
		}
		if ev.Err == nil {
			events = append(events, ev.Event)
		}
	}
	return events, err
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

func background() context.Context { return context.Background() }
