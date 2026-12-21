package inferencegw

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/openai/openai-go/v3/responses"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// ─── marshalResponsesEvent ────────────────────────────────────────────────────

func TestMarshalResponsesEvent_DeltaString(t *testing.T) {
	t.Parallel()
	// Simulate a synthesized event where Delta.OfString is set via UnmarshalJSON
	// so that JSON.OfString.Valid() returns true.
	raw := []byte(`{"type":"response.output_text.delta","delta":"Hello"}`)
	var ev responses.ResponseStreamEventUnion
	if err := json.Unmarshal(raw, &ev); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	out, err := marshalResponsesEvent(ev)
	if err != nil {
		t.Fatalf("marshalResponsesEvent: %v", err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	if string(m["delta"]) != `"Hello"` {
		t.Errorf("delta = %s, want \"Hello\"", m["delta"])
	}
}

func TestMarshalResponsesEvent_EmptyStringDelta(t *testing.T) {
	t.Parallel()
	// An empty-string delta is a valid value and must be preserved, not deleted.
	raw := []byte(`{"type":"response.output_text.delta","delta":""}`)
	var ev responses.ResponseStreamEventUnion
	if err := json.Unmarshal(raw, &ev); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	out, err := marshalResponsesEvent(ev)
	if err != nil {
		t.Fatalf("marshalResponsesEvent: %v", err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	if _, ok := m["delta"]; !ok {
		t.Error("delta key missing for empty-string delta; should be present")
	}
	if string(m["delta"]) != `""` {
		t.Errorf("delta = %s, want \"\"", m["delta"])
	}
}

func TestMarshalResponsesEvent_NoDelta(t *testing.T) {
	t.Parallel()
	// Events without a delta field (e.g. response.completed) must not have a
	// spurious delta key added.
	raw := []byte(`{"type":"response.completed","sequence_number":5}`)
	var ev responses.ResponseStreamEventUnion
	if err := json.Unmarshal(raw, &ev); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	out, err := marshalResponsesEvent(ev)
	if err != nil {
		t.Fatalf("marshalResponsesEvent: %v", err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	if _, ok := m["delta"]; ok {
		t.Errorf("delta key should be absent for non-delta event, got %s", m["delta"])
	}
}

// ─── responsesErrorEventPayload ────────────────────────────────────────────────

func TestResponsesErrorEventPayload_FlatShape(t *testing.T) {
	t.Parallel()
	// ai-sdk validates the Responses "error" event against a flat schema —
	// {"type":"error","code":...,"message":...,"param":...,"sequence_number":...} —
	// not the chat-completions {"error":{...}} envelope this used to emit.
	apiErr := api.BadRequestError("invalid_request", "boom", nil)
	payload := responsesErrorEventPayload(apiErr, 7)

	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, present := m["error"]; present {
		t.Errorf("payload must not nest fields under an \"error\" key: %s", b)
	}
	var typ, code, message string
	_ = json.Unmarshal(m["type"], &typ)
	_ = json.Unmarshal(m["code"], &code)
	_ = json.Unmarshal(m["message"], &message)
	if typ != "error" {
		t.Errorf("type = %q, want error", typ)
	}
	if code != "invalid_request" {
		t.Errorf("code = %q, want invalid_request", code)
	}
	if message != "boom" {
		t.Errorf("message = %q, want boom", message)
	}
	var seq int64
	_ = json.Unmarshal(m["sequence_number"], &seq)
	if seq != 7 {
		t.Errorf("sequence_number = %d, want 7", seq)
	}
}

// ─── sanitizeTools ────────────────────────────────────────────────────────────

func TestSanitizeTools_KnownTypesPassThrough(t *testing.T) {
	t.Parallel()
	body := []byte(`{"model":"m","tools":[{"type":"function","name":"exec","strict":false,"parameters":{}}]}`)
	out, dropped := sanitizeTools(body)
	if len(dropped) != 0 {
		t.Errorf("dropped = %d, want 0", len(dropped))
	}
	if string(out) != string(body) {
		t.Errorf("body changed unexpectedly")
	}
}

func TestSanitizeTools_NamespaceToolDropped(t *testing.T) {
	t.Parallel()
	// After the v3.39.0 upgrade "namespace" is a recognized type — sanitizeTools
	// must pass it through unchanged and report zero drops.
	body := []byte(`{"model":"m","tools":[` +
		`{"type":"function","name":"exec","strict":false,"parameters":{}},` +
		`{"type":"namespace","name":"multi_agent_v1","tools":[]}` +
		`]}`)
	out, dropped := sanitizeTools(body)
	if len(dropped) != 0 {
		t.Errorf("dropped = %d, want 0 (namespace is recognized in v3)", len(dropped))
	}

	// Both tools must decode correctly.
	var params responses.ResponseNewParams
	if err := params.UnmarshalJSON(out); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if len(params.Tools) != 2 {
		t.Errorf("Tools count = %d, want 2", len(params.Tools))
	}
}

func TestSanitizeTools_WebSearchAliasDropped(t *testing.T) {
	t.Parallel()
	// After the v3.39.0 upgrade "web_search" is a recognized type — sanitizeTools
	// must pass it through unchanged and report zero drops.
	body := []byte(`{"model":"m","tools":[` +
		`{"type":"function","name":"exec","strict":false,"parameters":{}},` +
		`{"type":"web_search","external_web_access":false}` +
		`]}`)
	out, dropped := sanitizeTools(body)
	if len(dropped) != 0 {
		t.Errorf("dropped = %d, want 0 (web_search is recognized in v3)", len(dropped))
	}

	var params responses.ResponseNewParams
	if err := params.UnmarshalJSON(out); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if len(params.Tools) != 2 {
		t.Errorf("Tools count = %d, want 2", len(params.Tools))
	}
}

func TestSanitizeTools_ShellAndApplyPatchPassThrough(t *testing.T) {
	t.Parallel()
	// openai-go v3.55.0 registers "shell" and "apply_patch", which Codex CLI
	// sends for its native tools. sanitizeTools must pass them through and
	// report zero drops; before the upgrade they were unknown and removed.
	body := []byte(`{"model":"m","tools":[` +
		`{"type":"function","name":"exec","strict":false,"parameters":{}},` +
		`{"type":"shell"},` +
		`{"type":"apply_patch"}` +
		`]}`)
	out, dropped := sanitizeTools(body)
	if len(dropped) != 0 {
		t.Errorf("dropped = %d, want 0 (shell and apply_patch are recognized in v3.55)", len(dropped))
	}

	var params responses.ResponseNewParams
	if err := params.UnmarshalJSON(out); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if len(params.Tools) != 3 {
		t.Errorf("Tools count = %d, want 3", len(params.Tools))
	}
}

func TestSanitizeTools_NoToolsKey(t *testing.T) {
	t.Parallel()
	body := []byte(`{"model":"m","stream":true}`)
	out, dropped := sanitizeTools(body)
	if len(dropped) != 0 {
		t.Errorf("dropped = %d, want 0", len(dropped))
	}
	if string(out) != string(body) {
		t.Errorf("body changed when no tools key present")
	}
}

func TestSanitizeTools_RealCodexPayload(t *testing.T) {
	t.Parallel()
	// After the v3.39.0 upgrade all 10 Codex CLI tools are recognized natively.
	// sanitizeTools must pass all through and report zero drops.
	body := []byte(`{"model":"anthropic/claude-sonnet-4-6","stream":true,"tools":[` +
		`{"type":"function","name":"exec_command","strict":false,"parameters":{"type":"object","properties":{"cmd":{"type":"string"}},"required":["cmd"]}},` +
		`{"type":"function","name":"write_stdin","strict":false,"parameters":{"type":"object","properties":{"chars":{"type":"string"}},"required":[]}},` +
		`{"type":"function","name":"update_plan","strict":false,"parameters":{"type":"object","properties":{},"required":[]}},` +
		`{"type":"function","name":"request_user_input","strict":false,"parameters":{"type":"object","properties":{},"required":[]}},` +
		`{"type":"function","name":"view_image","strict":false,"parameters":{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}},` +
		`{"type":"namespace","name":"multi_agent_v1","tools":[]},` +
		`{"type":"function","name":"get_goal","strict":false,"parameters":{"type":"object","properties":{},"required":[]}},` +
		`{"type":"function","name":"create_goal","strict":false,"parameters":{"type":"object","properties":{},"required":[]}},` +
		`{"type":"function","name":"update_goal","strict":false,"parameters":{"type":"object","properties":{},"required":[]}},` +
		`{"type":"web_search","external_web_access":false}` +
		`]}`)

	out, dropped := sanitizeTools(body)
	if len(dropped) != 0 {
		t.Errorf("dropped = %d, want 0 — all Codex CLI tool types are recognized in v3", len(dropped))
	}

	var params responses.ResponseNewParams
	if err := params.UnmarshalJSON(out); err != nil {
		t.Fatalf("UnmarshalJSON after sanitize: %v", err)
	}
	if len(params.Tools) != 10 {
		t.Errorf("Tools count = %d, want 10", len(params.Tools))
	}
}

func TestSanitizeTools_TrulyUnknownTypeDropped(t *testing.T) {
	t.Parallel()
	// A fabricated type that is not in knownToolTypes must still be dropped.
	// This confirms the shim remains effective as a forward-compatibility layer
	// for tool types added after the current SDK version.
	body := []byte(`{"model":"m","tools":[` +
		`{"type":"function","name":"exec","strict":false,"parameters":{}},` +
		`{"type":"future_tool_xyz","name":"future_tool"}` +
		`]}`)
	out, dropped := sanitizeTools(body)
	if len(dropped) != 1 {
		t.Errorf("dropped = %d, want 1", len(dropped))
	}
	if dropped[0].Name != "future_tool" || dropped[0].Type != "future_tool_xyz" {
		t.Errorf("unexpected dropped entry: %+v", dropped[0])
	}

	var params responses.ResponseNewParams
	if err := params.UnmarshalJSON(out); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if len(params.Tools) != 1 {
		t.Errorf("Tools count = %d, want 1", len(params.Tools))
	}
	if params.Tools[0].OfFunction == nil || params.Tools[0].OfFunction.Name != "exec" {
		t.Errorf("unexpected tool: %+v", params.Tools[0])
	}
}

// ─── sanitizeInputItems ────────────────────────────────────────────────────────

func TestSanitizeInputItems_AiSDKShapeBackfillsType(t *testing.T) {
	t.Parallel()
	// This is the exact shape ai-sdk (OpenCode's LLM runtime) sends: a message
	// item with "role" and "content" but no "type". Without sanitizeInputItems,
	// the SDK's discriminator can't classify it and drops the whole input array.
	body := []byte(`{"model":"openai/gpt-5-6-terra","input":[` +
		`{"role":"user","content":[{"type":"input_text","text":"Reply with the single word: done"}]}` +
		`],"max_output_tokens":16}`)

	out := sanitizeInputItems(body)

	var params responses.ResponseNewParams
	if err := params.UnmarshalJSON(out); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if len(params.Input.OfInputItemList) != 1 {
		t.Fatalf("input items = %d, want 1", len(params.Input.OfInputItemList))
	}
	item := params.Input.OfInputItemList[0]
	if item.OfMessage == nil {
		t.Fatalf("expected item to decode as EasyInputMessage (OfMessage), got %+v", item)
	}
	if item.OfMessage.Role != "user" {
		t.Errorf("role = %q, want user", item.OfMessage.Role)
	}
}

func TestSanitizeInputItems_CodexShapeUnchanged(t *testing.T) {
	t.Parallel()
	// Codex already sends an explicit "type":"message" — sanitizeInputItems must
	// not alter a request that already decodes correctly.
	body := []byte(`{"model":"m","input":[` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}` +
		`]}`)

	out := sanitizeInputItems(body)
	if string(out) != string(body) {
		t.Errorf("body changed unexpectedly:\ngot:  %s\nwant: %s", out, body)
	}
}

func TestSanitizeInputItems_MixedArrayBothItemsSurvive(t *testing.T) {
	t.Parallel()
	// One item already has "type":"message", the other (ai-sdk shape) doesn't.
	// Both must decode after sanitization — the SDK drops the whole array if
	// even one element is unclassifiable.
	body := []byte(`{"model":"m","input":[` +
		`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi","annotations":[]}]},` +
		`{"role":"user","content":[{"type":"input_text","text":"bye"}]}` +
		`]}`)

	out := sanitizeInputItems(body)

	var params responses.ResponseNewParams
	if err := params.UnmarshalJSON(out); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if len(params.Input.OfInputItemList) != 2 {
		t.Fatalf("input items = %d, want 2", len(params.Input.OfInputItemList))
	}
}

func TestSanitizeInputItems_NoInputKey(t *testing.T) {
	t.Parallel()
	body := []byte(`{"model":"m","stream":true}`)
	out := sanitizeInputItems(body)
	if string(out) != string(body) {
		t.Errorf("body changed when no input key present")
	}
}

func TestSanitizeInputItems_StringInputUnchanged(t *testing.T) {
	t.Parallel()
	// "input" as a plain string (OfString variant) is valid and must pass through.
	body := []byte(`{"model":"m","input":"hello"}`)
	out := sanitizeInputItems(body)
	if string(out) != string(body) {
		t.Errorf("body changed for string input")
	}
}

func TestSanitizeInputItems_ItemWithoutRoleUnchanged(t *testing.T) {
	t.Parallel()
	// An item with neither "role" nor "type" (e.g. malformed) is left alone;
	// sanitizeInputItems only backfills the specific role-but-no-type shape.
	body := []byte(`{"model":"m","input":[{"foo":"bar"}]}`)
	out := sanitizeInputItems(body)
	if string(out) != string(body) {
		t.Errorf("body changed for item without role")
	}
}

func TestResponsesEnvelopeRawInputCount(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		body string
		want int
	}{
		{"no input key", `{"model":"m"}`, 0},
		{"string input", `{"model":"m","input":"hi"}`, 0},
		{"empty array", `{"model":"m","input":[]}`, 0},
		{"two items", `{"model":"m","input":[{"role":"user"},{"role":"assistant"}]}`, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var env responsesEnvelope
			if err := json.Unmarshal([]byte(tc.body), &env); err != nil {
				t.Fatal(err)
			}
			got := env.rawInputCount
			if got != tc.want {
				t.Errorf("rawInputCount for %s = %d, want %d", tc.body, got, tc.want)
			}
		})
	}
}

// ─── handleResponses — 400 on unparseable input items ──────────────────────────

func TestHandleResponses_RejectsWhenInputItemsUnparseable(t *testing.T) {
	t.Parallel()
	// A fabricated input item shape that sanitizeInputItems cannot fix (no role,
	// no type) must not be silently forwarded upstream as an empty input; the
	// handler should reject with a 400 naming the mismatch.
	body := []byte(`{"model":"test-model","input":[{"foo":"bar"}]}`)

	cl := &captureLogger{}
	c := &Controller{
		svc:    &Service{logger: logging.NewLoggerWithOutput(io.Discard)},
		logger: cl,
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	c.handleResponses(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body = %s", w.Code, http.StatusBadRequest, w.Body.String())
	}
	var resp struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response body: %v", err)
	}
	if resp.Code != "invalid_request" {
		t.Errorf("code = %q, want invalid_request", resp.Code)
	}
}

// ─── handleResponses — Warn log on dropped tools ──────────────────────────────

// captureLogger records Warn calls so tests can assert on log output.
type captureLogger struct {
	mu    sync.Mutex
	warns []capturedWarn
}

type capturedWarn struct {
	msg    string
	fields []logging.Field
}

func (l *captureLogger) Debug(_ context.Context, _ string, _ ...logging.Field) {}
func (l *captureLogger) Info(_ context.Context, _ string, _ ...logging.Field)  {}
func (l *captureLogger) Error(_ context.Context, _ string, _ ...logging.Field) {}
func (l *captureLogger) Warn(ctx context.Context, msg string, fields ...logging.Field) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.warns = append(l.warns, capturedWarn{msg: msg, fields: fields})
}

func (l *captureLogger) warnCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.warns)
}

func (l *captureLogger) firstWarn() (capturedWarn, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.warns) == 0 {
		return capturedWarn{}, false
	}
	return l.warns[0], true
}

func TestHandleResponses_WarnOnDroppedTools(t *testing.T) {
	t.Parallel()
	// A request body containing one "future_tool_xyz" tool (unknown type) and
	// one function tool must trigger exactly one Warn log with the correct fields.
	body := []byte(`{"model":"test-model","tools":[` +
		`{"type":"function","name":"exec","strict":false,"parameters":{}},` +
		`{"type":"future_tool_xyz","name":"mystery_tool"}` +
		`]}`)

	cl := &captureLogger{}
	c := &Controller{
		svc:    &Service{logger: logging.NewLoggerWithOutput(io.Discard)},
		logger: cl,
	}

	req := httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	req.Header.Set("X-Kora-Translation", "best_effort")
	c.translation(c.handleResponses)(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected auth failure after sanitizing tools, got %d", w.Code)
	}
	if cl.warnCount() == 0 {
		t.Fatalf("no Warn calls recorded, want at least one about dropped tools")
	}
	warn, ok := cl.firstWarn()
	if !ok || !strings.Contains(warn.msg, "discarded optional unknown tools") {
		t.Errorf("first Warn message %q does not mention dropped tools", warn.msg)
	}

	fieldMap := make(map[string]any, len(warn.fields))
	for _, f := range warn.fields {
		fieldMap[f.Key] = f.Value
	}
	if len(fieldMap) != 1 || fieldMap["dropped_count"] != 1 || w.Header().Get(lossHeader) != "unknown_tool" {
		t.Fatalf("unsafe or missing loss report %v", fieldMap)
	}
}

func TestTranslationPolicy(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"strict", "compatible", "best_effort", "", "invalid"} {
		c := Controller{logger: logging.NewLoggerWithOutput(io.Discard)}
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.Header.Set("X-Kora-Translation", mode)
		w := httptest.NewRecorder()
		c.translation(func(_ http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			if allowUnknownTools(ctx) != (mode == "best_effort") {
				t.Errorf("unknown tool mode %q", mode)
			}
			f := requestFidelity(ctx)
			f.reset()
			if AllowTranslationLoss(ctx, "cache_control") != (mode != "strict") {
				t.Errorf("hint mode %q", mode)
			}
			f.reset()
			publishLosses(ctx, w)
			if strings.Contains(strings.Join(w.Header().Values(lossHeader), ","), "cache_control") {
				t.Fatal("previous attempt leaked")
			}
		})(w, req)
		if (w.Code == 400) != (mode == "invalid") {
			t.Errorf("mode %q status %d", mode, w.Code)
		}
	}
}

// ─── marshalResponsesResponse / marshalResponsesEvent wire-format ─────────────

// TestMarshalResponsesResponse_FunctionCallWireFormat verifies that
// marshalResponsesResponse produces a plain "arguments":"..." string in the wire
// JSON for function_call output items constructed via newFunctionCallItem.
// This is the end-to-end regression guard: the Responses API non-streaming path
// calls this helper instead of api.JSON to avoid the broken ResponseOutputItemUnion
// encoding.
func TestMarshalResponsesResponse_FunctionCallWireFormat(t *testing.T) {
	t.Parallel()
	// Build a function_call item by round-tripping through ResponseFunctionToolCall,
	// which is how the bridges construct items (via newFunctionCallItem).
	ftc := responses.ResponseFunctionToolCall{
		ID:        "ftc_1",
		CallID:    "call_1",
		Name:      "get_weather",
		Arguments: `{"city":"Berlin"}`,
		Status:    responses.ResponseFunctionToolCallStatusCompleted,
	}
	ftcBytes, _ := json.Marshal(ftc)
	var item responses.ResponseOutputItemUnion
	_ = json.Unmarshal(ftcBytes, &item)

	r := &responses.Response{
		ID:     "resp_1",
		Output: []responses.ResponseOutputItemUnion{item},
	}
	b, err := marshalResponsesResponse(r)
	if err != nil {
		t.Fatalf("marshalResponsesResponse: %v", err)
	}

	var parsed struct {
		Output []json.RawMessage `json:"output"`
	}
	if err := json.Unmarshal(b, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(parsed.Output) == 0 {
		t.Fatal("output array is empty")
	}
	var item0 map[string]json.RawMessage
	if err := json.Unmarshal(parsed.Output[0], &item0); err != nil {
		t.Fatalf("unmarshal item0: %v", err)
	}
	argsRaw, ok := item0["arguments"]
	if !ok {
		t.Fatal("arguments key missing from output item")
	}
	if len(argsRaw) == 0 || argsRaw[0] != '"' {
		t.Errorf("arguments = %s, want a JSON string (not an object)", argsRaw)
	}
	var argsStr string
	if err := json.Unmarshal(argsRaw, &argsStr); err != nil {
		t.Errorf("arguments is not a valid JSON string: %v", err)
	}
	if argsStr != `{"city":"Berlin"}` {
		t.Errorf("arguments string = %q, want {\"city\":\"Berlin\"}", argsStr)
	}
}

// TestMarshalResponsesEvent_FunctionCallInCompletedEvent verifies that
// marshalResponsesEvent correctly fixes function_call arguments inside the
// response.completed event's embedded Response.Output slice.
func TestMarshalResponsesEvent_FunctionCallInCompletedEvent(t *testing.T) {
	t.Parallel()
	ftc2 := responses.ResponseFunctionToolCall{
		ID: "ftc_ev", CallID: "call_ev", Name: "calc", Arguments: `{"x":42}`,
		Status: responses.ResponseFunctionToolCallStatusCompleted,
	}
	ftc2Bytes, _ := json.Marshal(ftc2)
	var item2 responses.ResponseOutputItemUnion
	_ = json.Unmarshal(ftc2Bytes, &item2)

	ev := responses.ResponseStreamEventUnion{
		Type: "response.completed",
		Response: responses.Response{
			ID:     "resp_ev",
			Output: []responses.ResponseOutputItemUnion{item2},
		},
	}

	b, err := marshalResponsesEvent(ev)
	if err != nil {
		t.Fatalf("marshalResponsesEvent: %v", err)
	}

	var parsed struct {
		Response struct {
			Output []json.RawMessage `json:"output"`
		} `json:"response"`
	}
	if err := json.Unmarshal(b, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(parsed.Response.Output) == 0 {
		t.Fatal("response.output array is empty")
	}
	var item0 map[string]json.RawMessage
	if err := json.Unmarshal(parsed.Response.Output[0], &item0); err != nil {
		t.Fatalf("unmarshal item0: %v", err)
	}
	argsRaw, ok := item0["arguments"]
	if !ok {
		t.Fatal("arguments key missing from response.completed output item")
	}
	if len(argsRaw) == 0 || argsRaw[0] != '"' {
		t.Errorf("arguments = %s, want a JSON string (not an object)", argsRaw)
	}
}

// TestMarshalResponsesResponse_MessageItemWireFormat verifies that a message
// output item (text-only response) serializes with a clean content array on the
// wire — no extraneous fields, no zero-value garbage from encoding/json on the
// bare ResponseOutputItemUnion struct.
func TestMarshalResponsesResponse_MessageItemWireFormat(t *testing.T) {
	t.Parallel()

	// Build a message item exactly as the bridges do via newMessageItem.
	// We use the round-trip pattern directly since newMessageItem is unexported.
	msg := responses.ResponseOutputMessage{
		ID:      "msg_1",
		Status:  responses.ResponseOutputMessageStatusCompleted,
		Content: []responses.ResponseOutputMessageContentUnion{},
	}
	// Add text content via the ResponseOutputText round-trip.
	ot := responses.ResponseOutputText{
		Text:        "Hello from the model",
		Annotations: []responses.ResponseOutputTextAnnotationUnion{},
	}
	otBytes, _ := json.Marshal(ot)
	var cu responses.ResponseOutputMessageContentUnion
	_ = json.Unmarshal(otBytes, &cu)
	msg.Content = []responses.ResponseOutputMessageContentUnion{cu}

	msgBytes, _ := json.Marshal(msg)
	var item responses.ResponseOutputItemUnion
	_ = json.Unmarshal(msgBytes, &item)

	r := &responses.Response{
		ID:     "resp_msg",
		Output: []responses.ResponseOutputItemUnion{item},
	}
	b, err := marshalResponsesResponse(r)
	if err != nil {
		t.Fatalf("marshalResponsesResponse: %v", err)
	}

	var parsed struct {
		Output []json.RawMessage `json:"output"`
	}
	if err := json.Unmarshal(b, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(parsed.Output) == 0 {
		t.Fatal("output array is empty")
	}
	var item0 map[string]json.RawMessage
	if err := json.Unmarshal(parsed.Output[0], &item0); err != nil {
		t.Fatalf("unmarshal item0: %v", err)
	}

	// type must be "message"
	var typ string
	_ = json.Unmarshal(item0["type"], &typ)
	if typ != "message" {
		t.Errorf("type = %q, want message", typ)
	}

	// content must be a non-null array
	contentRaw, ok := item0["content"]
	if !ok {
		t.Fatal("content key missing from message item")
	}
	if len(contentRaw) == 0 || contentRaw[0] != '[' {
		t.Errorf("content = %s, want a JSON array", contentRaw)
	}

	// content[0].text must equal the original text
	var content []map[string]json.RawMessage
	if err := json.Unmarshal(contentRaw, &content); err != nil {
		t.Fatalf("unmarshal content: %v", err)
	}
	if len(content) == 0 {
		t.Fatal("content array is empty")
	}
	var text string
	_ = json.Unmarshal(content[0]["text"], &text)
	if text != "Hello from the model" {
		t.Errorf("content[0].text = %q, want \"Hello from the model\"", text)
	}

	// Extraneous zero-value fields that belong to other item types (function_call, etc.)
	// must be absent from a message item — these would be present if the bare
	// ResponseOutputItemUnion struct were marshaled directly.
	for _, unwanted := range []string{"call_id", "name", "namespace", "queries", "results"} {
		if _, present := item0[unwanted]; present {
			t.Errorf("unexpected field %q in message item wire output", unwanted)
		}
	}
}

// TestMarshalResponsesEvent_MessageItemInOutputItemAdded verifies that the
// item field in response.output_item.added events is correctly serialized
// when the item was built via newMessageItem.
func TestMarshalResponsesEvent_MessageItemInOutputItemAdded(t *testing.T) {
	t.Parallel()

	// Simulate an in_progress message item as built by the streaming bridges.
	msg := responses.ResponseOutputMessage{
		ID:     "msg_stream",
		Status: responses.ResponseOutputMessageStatusInProgress,
	}
	msgBytes, _ := json.Marshal(msg)
	var item responses.ResponseOutputItemUnion
	_ = json.Unmarshal(msgBytes, &item)

	ev := responses.ResponseStreamEventUnion{
		Type:        "response.output_item.added",
		OutputIndex: 0,
		Item:        item,
	}

	b, err := marshalResponsesEvent(ev)
	if err != nil {
		t.Fatalf("marshalResponsesEvent: %v", err)
	}

	var parsed struct {
		Item map[string]json.RawMessage `json:"item"`
	}
	if err := json.Unmarshal(b, &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if parsed.Item == nil {
		t.Fatal("item field missing from event")
	}

	var typ string
	_ = json.Unmarshal(parsed.Item["type"], &typ)
	if typ != "message" {
		t.Errorf("item.type = %q, want message", typ)
	}

	// No extraneous fields that belong to other item types.
	for _, unwanted := range []string{"call_id", "name", "namespace", "queries"} {
		if _, present := parsed.Item[unwanted]; present {
			t.Errorf("unexpected field %q in item wire output", unwanted)
		}
	}
}

// ─── handleResponsesStream — immediate failure ────────────────────────────────

// TestWriteResponsesSSE_ImmediateErrorReturnsHTTPStatus covers a provider that
// fails before emitting anything: the client gets the mapped HTTP status and
// the provider's message, not a 200 stream.
func TestWriteResponsesSSE_ImmediateErrorReturnsHTTPStatus(t *testing.T) {
	t.Parallel()

	events := make(chan ResponsesStreamResult, 1)
	events <- ResponsesStreamResult{Err: &ConnectorError{
		Provider:        ProviderBedrock,
		Code:            "UNAUTHORIZED",
		HTTPStatus:      401,
		ProviderMessage: "Your subscription to the model is being set up",
	}}
	close(events)

	c := &Controller{logger: logging.NewLoggerWithOutput(io.Discard)}
	w := httptest.NewRecorder()

	c.writeResponsesSSE(context.Background(), w, events)

	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", w.Code, http.StatusServiceUnavailable)
	}
	if ct := w.Header().Get("Content-Type"); strings.Contains(ct, "event-stream") {
		t.Errorf("Content-Type = %q, want a non-stream error response", ct)
	}
	if !strings.Contains(w.Body.String(), "Your subscription to the model is being set up") {
		t.Errorf("body %q does not carry the provider message", w.Body.String())
	}
}

// TestWriteResponsesSSE_MidStreamErrorEmitsErrorEvent covers a provider that
// fails after the stream has started: an error event carrying the provider
// message follows the forwarded events, with the next sequence number.
func TestWriteResponsesSSE_MidStreamErrorEmitsErrorEvent(t *testing.T) {
	t.Parallel()

	var ev responses.ResponseStreamEventUnion
	if err := json.Unmarshal([]byte(`{"type":"response.created","sequence_number":0}`), &ev); err != nil {
		t.Fatal(err)
	}
	events := make(chan ResponsesStreamResult, 2)
	events <- ResponsesStreamResult{Event: ev}
	events <- ResponsesStreamResult{Err: &ConnectorError{
		Provider:        ProviderBedrock,
		Code:            "UNAUTHORIZED",
		HTTPStatus:      401,
		ProviderMessage: "Your subscription to the model is being set up",
	}}
	close(events)

	c := &Controller{logger: logging.NewLoggerWithOutput(io.Discard)}
	w := httptest.NewRecorder()

	c.writeResponsesSSE(context.Background(), w, events)

	body := w.Body.String()
	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 for a started stream", w.Code)
	}
	if !strings.Contains(body, "event: error") {
		t.Fatalf("no error event in %q", body)
	}
	if !strings.Contains(body, "Your subscription to the model is being set up") {
		t.Errorf("error event does not carry the provider message: %q", body)
	}
	if !strings.Contains(body, `"sequence_number":1`) {
		t.Errorf("error event should carry sequence 1: %q", body)
	}
}

// TestWriteResponsesSSE_ImmediateInvalidRequestReturns400 covers a provider
// that rejects the request before streaming: the client gets a 400 with the
// provider's message, as it would from the non-streaming call.
func TestWriteResponsesSSE_ImmediateInvalidRequestReturns400(t *testing.T) {
	t.Parallel()

	events := make(chan ResponsesStreamResult, 1)
	events <- ResponsesStreamResult{Err: &ConnectorError{
		Provider:        ProviderBedrock,
		Code:            "INVALID_REQUEST",
		HTTPStatus:      400,
		ProviderMessage: "Unsupported parameter: 'temperature'",
	}}
	close(events)

	c := &Controller{logger: logging.NewLoggerWithOutput(io.Discard)}
	w := httptest.NewRecorder()

	c.writeResponsesSSE(context.Background(), w, events)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
	if !strings.Contains(w.Body.String(), "Unsupported parameter: 'temperature'") {
		t.Errorf("body %q does not carry the provider message", w.Body.String())
	}
}

// TestWriteResponsesSSE_EmptyStreamEndsWithDone covers a provider stream that
// closes without any event: the client gets a 200 stream ended by [DONE].
func TestWriteResponsesSSE_EmptyStreamEndsWithDone(t *testing.T) {
	t.Parallel()

	events := make(chan ResponsesStreamResult)
	close(events)

	c := &Controller{logger: logging.NewLoggerWithOutput(io.Discard)}
	w := httptest.NewRecorder()

	c.writeResponsesSSE(context.Background(), w, events)

	if w.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", w.Code)
	}
	if w.Body.String() != "data: [DONE]\n\n" {
		t.Errorf("body = %q, want only the [DONE] frame", w.Body.String())
	}
}

// TestStreamProviderError checks that only a bare connector error is wrapped
// as a provider error. Other errors keep their own mapping and message.
func TestStreamProviderError(t *testing.T) {
	t.Parallel()

	var connErr error = &ConnectorError{Provider: ProviderBedrock, Code: "UNKNOWN"}
	if got := streamProviderError(connErr); !errors.Is(got, ErrProviderError) || !errors.Is(got, connErr) {
		t.Errorf("connector error: got %v, want it wrapped in ErrProviderError", got)
	}

	wrapped := fmt.Errorf("%w: %w", ErrProviderError, connErr)
	if got := streamProviderError(wrapped); got != wrapped {
		t.Errorf("already wrapped: got %v, want it unchanged", got)
	}

	budget := fmt.Errorf("%w: run ceiling", ErrBudgetExceeded)
	if got := streamProviderError(budget); got != budget {
		t.Errorf("budget error: got %v, want it unchanged", got)
	}
}

func TestSyntheticResponseDeltaWire(t *testing.T) {
	for _, tc := range []struct {
		event responses.ResponseStreamEventUnion
		want  string
	}{
		{responses.ResponseStreamEventUnion{Type: "response.function_call_arguments.delta", Arguments: "{"}, `"delta":"{"`},
		{responses.ResponseStreamEventUnion{Type: "response.function_call_arguments.done", Arguments: "{}"}, `"arguments":"{}"`},
		{responses.ResponseStreamEventUnion{Type: "response.content_part.done", Text: "hello"}, `"part":{"annotations":[],"text":"hello","type":"output_text"}`},
	} {
		b, err := marshalResponsesEvent(tc.event)
		if err != nil || !bytes.Contains(b, []byte(tc.want)) {
			t.Fatalf("expected %s, got %s (%v)", tc.want, b, err)
		}
	}
}

func TestRestoreOutputHistorySkipsInputAndUnalignedItems(t *testing.T) {
	var env responsesEnvelope
	if err := json.Unmarshal([]byte(`{"input":[{"type":"message","role":"assistant","content":[{"type":"input_text","text":"keep"}]}]}`), &env); err != nil {
		t.Fatal(err)
	}
	items := env.Params.Input.OfInputItemList
	if len(items) != 1 || items[0].OfMessage == nil {
		t.Fatalf("unexpected input shape: %+v", items)
	}
	original := items[0].OfMessage
	parts := original.Content.OfInputItemContentList
	if len(parts) != 1 || parts[0].OfInputText == nil || parts[0].OfInputText.Text != "keep" {
		t.Fatal("assistant input_text changed")
	}
	output := json.RawMessage(`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"replace"}]}`)
	restoreOutputHistory([]json.RawMessage{output, output}, items)
	if items[0].OfMessage != original {
		t.Fatal("mismatched item counts rewrote assistant history")
	}
}

func TestCodexReplayKeepsAssistantOutput(t *testing.T) {
	for _, extra := range []string{"", `"id":"msg_1","status":"completed",`} {
		raw := []byte(`{"model":"test","input":[{"type":"message","role":"assistant",` + extra + `"phase":"final_answer","content":[{"type":"output_text","text":"hello"},{"type":"refusal","refusal":"world"}]}]}`)
		var env responsesEnvelope
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatal(err)
		}
		m := env.Params.Input.OfInputItemList[0].OfOutputMessage
		if m == nil || m.Phase != "final_answer" || len(m.Content) != 2 || m.Content[0].OfOutputText.Text != "hello" || m.Content[1].OfRefusal.Refusal != "world" {
			t.Fatalf("lost assistant content: %+v", m)
		}
		if extra != "" && m.ID != "msg_1" {
			t.Fatal("lost message id")
		}
	}
}

func TestNativeFailureEndsWithoutSuccessTrailer(t *testing.T) {
	ch := make(chan ResponsesStreamResult, 1)
	var event responses.ResponseStreamEventUnion
	if err := json.Unmarshal([]byte(`{"type":"response.failed","response":{"status":"failed"}}`), &event); err != nil {
		t.Fatal(err)
	}
	ch <- ResponsesStreamResult{Event: event}
	close(ch)
	w := httptest.NewRecorder()
	new(Controller).writeResponsesSSE(t.Context(), w, ch)
	if got := w.Body.String(); !strings.Contains(got, "response.failed") || strings.Contains(got, "[DONE]") {
		t.Fatal(got)
	}
}

func TestRejectUnknownRequiredTools(t *testing.T) {
	c := Controller{logger: logging.NewLoggerWithOutput(io.Discard)}
	for _, tc := range []struct{ mode, choice string }{
		{"strict", `"auto"`}, {"compatible", `"auto"`}, {"best_effort", `"required"`}, {"best_effort", `{"type":"function","name":"f"}`}, {"best_effort", `{"type":"web_search"}`}, {"best_effort", `{"type":"custom","name":"future"}`}, {"best_effort", `{"type":"allowed_tools","mode":"auto","tools":[]}`},
	} {
		body := `{"input":"hi","tools":[{"type":"future_tool"}],"tool_choice":` + tc.choice + `}`
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		req.Header.Set("X-Kora-Translation", tc.mode)
		w := httptest.NewRecorder()
		c.translation(c.handleResponses)(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s %s: %d", tc.mode, tc.choice, w.Code)
		}
	}
}

func TestDetachedLossSnapshot(t *testing.T) {
	c := Controller{logger: logging.NewLoggerWithOutput(io.Discard)}
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.Header.Set("X-Kora-Translation", " Strict ")
	w := httptest.NewRecorder()
	c.translation(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if AllowTranslationLoss(ctx, "sampling") {
			t.Fatal("strict mode lost")
		}
		publishLosses(ctx, w)
		done := make(chan struct{})
		go func() { defer close(done); requestFidelity(ctx).reset(); AllowTranslationLoss(ctx, "thinking") }()
		w.Header().Set("Content-Type", "application/json")
		<-done
		if w.Header().Get(lossHeader) != "sampling" {
			t.Fatal("late writes changed the header")
		}
	})(w, req)
	if w.Code != 200 {
		t.Fatalf("status %d", w.Code)
	}
}
