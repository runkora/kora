package bedrock

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	anthropicOption "github.com/anthropics/anthropic-sdk-go/option"

	"github.com/runkora/kora/backend/internal/inferencegw"
)

func connError(t *testing.T, err error) *inferencegw.ConnectorError {
	t.Helper()
	var ce *inferencegw.ConnectorError
	if !errors.As(err, &ce) {
		t.Fatalf("error %v is not a ConnectorError", err)
	}
	return ce
}

func TestBridgeMessages_NonStream(t *testing.T) {
	t.Parallel()
	rt := newFakeRuntime(t, sseResponder(textEvents("Hello")...))
	ctx, accepted := inferencegw.WithAcceptedSignal(background())

	msg, err := rt.connector().AnthropicMessages(ctx, messagesParams(t, glmModel, "Bash"))
	if err != nil {
		t.Fatalf("AnthropicMessages: %v", err)
	}

	reqs := rt.requests()
	if len(reqs) != 1 || reqs[0].Method != http.MethodPost || reqs[0].Path != "/openai/v1/responses" {
		t.Fatalf("requests = %+v, want one POST /openai/v1/responses", reqs)
	}
	body := reqs[0].Body
	if body["stream"] != true || body["store"] != false || body["model"] != glmModel {
		t.Errorf("stream %v store %v model %v", body["stream"], body["store"], body["model"])
	}
	for _, key := range []string{"user", "stop", "stop_sequences"} {
		if _, ok := body[key]; ok {
			t.Errorf("request body has %q", key)
		}
	}
	if len(msg.Content) != 1 || msg.Content[0].Text != "Hello" || msg.StopReason != "end_turn" {
		t.Errorf("message = %+v", msg)
	}
	if u := msg.Usage; u.InputTokens != 50 || u.CacheReadInputTokens != 40 || u.CacheCreationInputTokens != 10 || u.OutputTokens != 5 {
		t.Errorf("usage = %+v", u)
	}
	select {
	case <-accepted:
	default:
		t.Errorf("NotifyAccepted did not fire")
	}
}

func TestBridgeMessagesStream(t *testing.T) {
	t.Parallel()
	rt := newFakeRuntime(t, sseResponder(textEvents("Hello")...))
	ctx, accepted := inferencegw.WithAcceptedSignal(background())

	ch, err := rt.connector().AnthropicMessagesStream(ctx, messagesParams(t, glmModel, "Bash"))
	if err != nil {
		t.Fatalf("AnthropicMessagesStream: %v", err)
	}
	first := <-ch
	if first.Err != nil || first.Event.Type != "message_start" {
		t.Fatalf("first event = %+v", first)
	}
	select {
	case <-accepted:
	case <-time.After(time.Second):
		t.Errorf("NotifyAccepted did not fire on the first event")
	}
	rest, err := collect(ch)
	if err != nil {
		t.Fatalf("stream error: %v", err)
	}
	last := rest[len(rest)-1]
	if last.Type != "message_stop" {
		t.Errorf("last event = %s, want message_stop", last.Type)
	}
	var msg anthropic.Message
	for _, ev := range append([]anthropic.MessageStreamEventUnion{first.Event}, rest...) {
		if err = msg.Accumulate(ev); err != nil {
			t.Fatalf("Accumulate: %v", err)
		}
	}
	if msg.Content[0].Text != "Hello" {
		t.Errorf("text = %q", msg.Content[0].Text)
	}
}

func TestBridge_ClaudeStillUsesAnthropicClient(t *testing.T) {
	t.Parallel()
	var hits int
	anthropicSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(claudeSSE))
	}))
	t.Cleanup(anthropicSrv.Close)
	rt := newFakeRuntime(t, func(w http.ResponseWriter, _ recorded) {
		t.Errorf("a Claude model reached the OpenAI client")
		w.WriteHeader(http.StatusTeapot)
	})
	c := rt.connector()
	client := anthropic.NewClient(anthropicOption.WithBaseURL(anthropicSrv.URL), anthropicOption.WithAPIKey("k"), anthropicOption.WithMaxRetries(0))
	c.anthropicClient = &client

	ch, err := c.AnthropicMessagesStream(background(), messagesParams(t, "claude-haiku-4-5", "Bash"))
	if err != nil {
		t.Fatalf("AnthropicMessagesStream: %v", err)
	}
	if _, err = collect(ch); err != nil || hits != 1 {
		t.Errorf("Claude stream: error %v, anthropic hits %d", err, hits)
	}
	if len(rt.requests()) != 0 {
		t.Errorf("OpenAI client was called")
	}
}

func TestBridge_RefusesUnlistedModels(t *testing.T) {
	t.Parallel()
	rt := newFakeRuntime(t, func(w http.ResponseWriter, _ recorded) {
		t.Errorf("a refused model reached upstream")
		w.WriteHeader(http.StatusTeapot)
	})
	c := rt.connector()
	// The registry says Mantle serves this id, so the bridge must not take it.
	registry := map[string]backendID{"us.zai.glm-5.3": backendMantle}
	c.modelRegistry.Store(&registry)

	models := []string{
		"us.zai.glm-5",
		"openai.gpt-oss-120b",
		"amazon.titan-embed-text-v2:0",
		glmModel, // on the allow-list, but the registry says Mantle
	}
	for _, model := range models {
		t.Run(model, func(t *testing.T) {
			_, err := c.AnthropicMessages(background(), messagesParams(t, model, "Bash"))
			assertRefused(t, err)
			ch, err := c.AnthropicMessagesStream(background(), messagesParams(t, model, "Bash"))
			if ch != nil {
				t.Errorf("stream channel returned for a refused model")
			}
			assertRefused(t, err)
		})
	}
	if len(rt.requests()) != 0 {
		t.Errorf("upstream was called")
	}
}

func assertRefused(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("model was served, want MODEL_NOT_SUPPORTED")
	}
	if ce := connError(t, err); ce.Code != "MODEL_NOT_SUPPORTED" || ce.Retryable || ce.RequestRejected {
		t.Errorf("error = %+v, want MODEL_NOT_SUPPORTED, not retryable, not request-rejected", ce)
	}
}

func wireTools(req recorded) (tool string, calls []string, choice string) {
	tool = toolNameFromRequest(req)
	input, _ := req.Body["input"].([]any)
	for _, it := range input {
		if m, ok := it.(map[string]any); ok && m["type"] == "function_call" {
			calls = append(calls, fmt.Sprint(m["name"]))
		}
	}
	if m, ok := req.Body["tool_choice"].(map[string]any); ok {
		choice = fmt.Sprint(m["name"])
	}
	return tool, calls, choice
}

func TestBridge_LongToolName(t *testing.T) {
	t.Parallel()
	original := strings.Repeat("t", 65)
	respond := func(w http.ResponseWriter, req recorded) { writeSSE(w, toolCallEvents(toolNameFromRequest(req))) }

	t.Run("non-stream", func(t *testing.T) {
		rt := newFakeRuntime(t, respond)
		msg, err := rt.connector().AnthropicMessages(background(), messagesParams(t, glmModel, original))
		if err != nil {
			t.Fatal(err)
		}
		tool, calls, choice := wireTools(rt.requests()[0])
		if tool == original || len(tool) > 64 || len(calls) != 1 || calls[0] != tool || choice != tool {
			t.Errorf("upstream saw tools %q history %v choice %q", tool, calls, choice)
		}
		if msg.Content[0].Type != "tool_use" || msg.Content[0].Name != original {
			t.Errorf("client tool_use = %+v, want the original name", msg.Content[0])
		}
	})
	t.Run("stream", func(t *testing.T) {
		rt := newFakeRuntime(t, respond)
		ch, err := rt.connector().AnthropicMessagesStream(background(), messagesParams(t, glmModel, original))
		if err != nil {
			t.Fatal(err)
		}
		events, err := collect(ch)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, ev := range events {
			if ev.Type == "content_block_start" {
				found = strings.Contains(ev.RawJSON(), `"name":"`+original+`"`)
			}
		}
		if !found {
			t.Errorf("content_block_start does not carry the original tool name")
		}
	})
}

func TestBridge_PerEntryOptionsOnWire(t *testing.T) {
	t.Parallel()
	original := strings.Repeat("k", 128)
	tests := []struct {
		model       string
		maxOutput   float64
		aliased     bool
		inputImages bool
	}{
		{glmModel, 131072, true, false},
		{kimiModel, 200000, false, true},
	}
	for _, tc := range tests {
		t.Run(tc.model, func(t *testing.T) {
			rt := newFakeRuntime(t, func(w http.ResponseWriter, _ recorded) { writeSSE(w, textEvents("ok")) })
			ch, err := rt.connector().AnthropicMessagesStream(background(), messagesParams(t, tc.model, original))
			if err != nil {
				t.Fatal(err)
			}
			if _, err = collect(ch); err != nil {
				t.Fatal(err)
			}
			req := rt.requests()[0]
			tool, calls, choice := wireTools(req)
			if aliased := tool != original; aliased != tc.aliased || calls[0] != tool || choice != tool {
				t.Errorf("tool %q history %v choice %q, aliased want %v", tool, calls, choice, tc.aliased)
			}
			if req.Body["max_output_tokens"] != tc.maxOutput {
				t.Errorf("max_output_tokens = %v, want %v", req.Body["max_output_tokens"], tc.maxOutput)
			}
			raw, _ := json.Marshal(req.Body)
			if got := strings.Contains(string(raw), "input_image"); got != tc.inputImages {
				t.Errorf("input_image on the wire = %v, want %v", got, tc.inputImages)
			}
			if !strings.Contains(string(raw), "prompt_cache_breakpoint") {
				t.Errorf("no prompt_cache_breakpoint on the wire: the resolver is not wired to the allow-list")
			}
			if _, ok := req.Body["user"]; ok {
				t.Errorf("request has user")
			}
		})
	}
}

// The handler writes the raw JSON of the accumulated message, so it must have
// the Anthropic shape with no SDK zero values.
func TestBridge_NonStreamRawJSON(t *testing.T) {
	t.Parallel()
	rt := newFakeRuntime(t, sseResponder(toolCallEvents("Bash")...))
	msg, err := rt.connector().AnthropicMessages(background(), messagesParams(t, glmModel, "Bash"))
	if err != nil {
		t.Fatal(err)
	}
	var resp map[string]json.RawMessage
	if err = json.Unmarshal([]byte(msg.RawJSON()), &resp); err != nil {
		t.Fatalf("raw message is not JSON: %v: %s", err, msg.RawJSON())
	}
	for _, key := range []string{"content", "id", "model", "role", "stop_reason", "type", "usage"} {
		if _, ok := resp[key]; !ok {
			t.Errorf("raw message has no %q: %s", key, msg.RawJSON())
		}
	}
	if string(resp["stop_reason"]) != `"tool_use"` {
		t.Errorf("stop_reason = %s", resp["stop_reason"])
	}
	var blocks []map[string]json.RawMessage
	if err = json.Unmarshal(resp["content"], &blocks); err != nil || len(blocks) != 1 {
		t.Fatalf("content = %s (error %v)", resp["content"], err)
	}
	if got := slices.Sorted(maps.Keys(blocks[0])); !slices.Equal(got, []string{"id", "input", "name", "type"}) {
		t.Errorf("tool_use keys = %v, want [id input name type]", got)
	}
	if string(blocks[0]["input"]) != `{"n":1}` {
		t.Errorf("tool_use input = %s", blocks[0]["input"])
	}
}

func TestBridge_KimiRecordedStream(t *testing.T) {
	t.Parallel()
	recording := readFile(t, "../bifrostbridge/testdata/kimi_k3_1_glue_stream.sse")
	rt := newFakeRuntime(t, func(w http.ResponseWriter, _ recorded) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, recording)
	})
	msg, err := rt.connector().AnthropicMessages(background(), messagesParams(t, kimiModel, "Bash"))
	if err != nil {
		t.Fatal(err)
	}
	if len(msg.Content) != 2 || msg.Content[0].Type != "thinking" || msg.Content[0].Thinking == "" || msg.Content[1].Text != "What would you like me to do?" {
		t.Errorf("blocks = %+v", msg.Content)
	}
	if msg.Usage.InputTokens != 7 || msg.Usage.CacheCreationInputTokens != 387 || msg.Usage.OutputTokens != 105 {
		t.Errorf("usage = %+v", msg.Usage)
	}
}

func TestBridge_MidStreamFailure(t *testing.T) {
	t.Parallel()
	failed := `{"type":"response.failed","sequence_number":50,"response":{"id":"resp_1","object":"response","status":"failed","model":"` + runtimeModel + `","error":{"code":"server_error","message":"boom"},"output":[]}}`
	events := append(textEvents("par")[:6], failed)
	rt := newFakeRuntime(t, sseResponder(events...))
	ctx, accepted := inferencegw.WithAcceptedSignal(background())

	ch, err := rt.connector().AnthropicMessagesStream(ctx, messagesParams(t, glmModel, "Bash"))
	if err != nil {
		t.Fatalf("a failure after acceptance must come through the channel, got %v", err)
	}
	got, streamErr := collect(ch)
	if len(got) == 0 {
		t.Errorf("no events before the failure")
	}
	if ce := connError(t, streamErr); ce.Code != "PROVIDER_ERROR" || ce.Retryable || !strings.Contains(ce.Error(), "boom") {
		t.Errorf("stream error = %+v", ce)
	}
	select {
	case <-accepted:
	default:
		t.Errorf("NotifyAccepted did not fire before the failure")
	}

	_, err = rt.connector().AnthropicMessages(background(), messagesParams(t, glmModel, "Bash"))
	if ce := connError(t, err); ce.Code != "PROVIDER_ERROR" {
		t.Errorf("non-stream error = %+v", ce)
	}
}

func TestBridge_Truncated(t *testing.T) {
	t.Parallel()
	rt := newFakeRuntime(t, sseResponder(textEvents("part")[:6]...))
	ch, err := rt.connector().AnthropicMessagesStream(background(), messagesParams(t, glmModel, "Bash"))
	if err != nil {
		t.Fatal(err)
	}
	_, streamErr := collect(ch)
	if ce := connError(t, streamErr); ce.Code != "PROVIDER_ERROR" || !strings.Contains(ce.Error(), "terminal") {
		t.Errorf("stream error = %+v, want a truncation error", streamErr)
	}
}

// An error from opening the stream must come back from the method itself, so
// that retryTargets retries it or moves to the next target.
func TestBridge_OpenErrorsBeforeChannel(t *testing.T) {
	t.Parallel()
	const (
		throttled   = `{"error":{"message":"slow down","type":"rate_limit_error","param":null,"code":"rate_limit_exceeded"}}`
		missing     = `{"error":{"message":"Missing required parameter: 'input'.","type":"invalid_request_error","param":"input","code":"missing_required_parameter"}}`
		unsupported = `{"error":{"message":"The model 'zai.glm-5' does not support the '/openai/v1/responses' API","type":"invalid_request_error","param":null,"code":"validation_error"}}`
		denied      = `{"error":{"message":"zai.glm-5.3 is not available for this account.","type":"permission_denied_error","param":null,"code":"access_denied"}}`
		badKey      = `{"error":{"message":"invalid credentials","type":"invalid_request_error","param":null,"code":"unauthorized"}}`
	)
	tests := []struct {
		name       string
		status     int
		body       string
		code       string
		retryable  bool
		rejected   bool
		httpStatus int
	}{
		{"throttled", 429, throttled, "THROTTLED", true, false, 429},
		{"bad request", 400, missing, "INVALID_REQUEST", false, true, 400},
		{"unsupported API", 400, unsupported, "MODEL_NOT_SUPPORTED", false, false, 400},
		{"denied", 403, denied, "AUTH_FAILED", false, false, 403},
		{"bad credentials", 401, badKey, "AUTH_FAILED", false, false, 401},
		{"not found, even with the unsupported text", 404, unsupported, "MODEL_NOT_FOUND", false, false, 404},
		{"unavailable", 503, throttled, "PROVIDER_UNAVAILABLE", true, false, 503},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rt := newFakeRuntime(t, statusResponder(tc.status, tc.body))
			c := rt.connector()

			ch, err := c.AnthropicMessagesStream(background(), messagesParams(t, glmModel, "Bash"))
			if ch != nil || err == nil {
				t.Fatalf("stream = %v, error = %v, want the error and no channel", ch, err)
			}
			assertConnError(t, err, tc.code, tc.retryable, tc.rejected, tc.httpStatus)

			_, err = c.AnthropicMessages(background(), messagesParams(t, glmModel, "Bash"))
			assertConnError(t, err, tc.code, tc.retryable, tc.rejected, tc.httpStatus)
		})
	}
}

func assertConnError(t *testing.T, err error, code string, retryable, rejected bool, status int) {
	t.Helper()
	if err == nil {
		t.Fatalf("no error, want %s", code)
	}
	ce := connError(t, err)
	if ce.Code != code || ce.Retryable != retryable || ce.RequestRejected != rejected || ce.HTTPStatus != status {
		t.Errorf("error = code %s retryable %v rejected %v status %d, want %s %v %v %d",
			ce.Code, ce.Retryable, ce.RequestRejected, ce.HTTPStatus, code, retryable, rejected, status)
	}
}

func TestBridge_CacheKeyOnWire(t *testing.T) {
	t.Parallel()
	entry := func(flag bool) messagesModel {
		m := messagesModels["zai.glm-5.3"]
		m.PromptCacheKey = flag
		return m
	}
	agentRun := agentContext(t, "/run/run-42/v1/messages")
	tests := []struct {
		name    string
		ctx     context.Context
		flag    bool
		wantKey bool
	}{
		{"agent in a run, flag on", agentRun, true, true},
		{"agent in a run, flag off", agentRun, false, false},
		{"agent without a run", agentContext(t, "/v1/messages"), true, false},
		{"human with a run prefix", humanContext(t, "/run/run-42/v1/messages"), true, false},
		{"no claims", background(), true, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rt := newFakeRuntime(t, sseResponder(textEvents("ok")...))
			ch, err := rt.connector().bridgeMessagesStream(tc.ctx, messagesParams(t, glmModel, "Bash"), entry(tc.flag))
			if err != nil {
				t.Fatal(err)
			}
			if _, err = collect(ch); err != nil {
				t.Fatal(err)
			}
			body := rt.requests()[0].Body
			key, has := body["prompt_cache_key"]
			if has != tc.wantKey {
				t.Fatalf("prompt_cache_key present = %v, want %v", has, tc.wantKey)
			}
			if _, ok := body["user"]; ok {
				t.Errorf("request has user")
			}
			if tc.wantKey {
				if key != promptCacheKey(tc.ctx, []byte(testSecret)) || len(fmt.Sprint(key)) != 64 {
					t.Errorf("prompt_cache_key = %v", key)
				}
				if strings.Contains(fmt.Sprint(key), "user_abc") {
					t.Errorf("prompt_cache_key carries the client's id")
				}
			}
		})
	}
}

// When the stream ends early the bridge must close the upstream connection, so
// that Bedrock stops generating.
func TestBridge_ClosesUpstreamWhenStreamEnds(t *testing.T) {
	t.Parallel()
	closed := make(chan struct{})
	rt := newFakeRuntime(t, func(w http.ResponseWriter, req recorded) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: %s\n\n", createdEvent())
		fmt.Fprintf(w, "data: %s\n\n", `{"type":"error","sequence_number":3,"code":"x","message":"stop here","param":null}`)
		w.(http.Flusher).Flush()
		// Hold the connection open until the client closes it.
		<-req.Ctx.Done()
		close(closed)
	})
	_, err := rt.connector().AnthropicMessages(background(), messagesParams(t, glmModel, "Bash"))
	if err == nil {
		t.Fatalf("want an error")
	}
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Errorf("the upstream connection stayed open")
	}
}
