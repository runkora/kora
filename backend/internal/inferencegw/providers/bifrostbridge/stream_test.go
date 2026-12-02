package bifrostbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	anthropicbf "github.com/maximhq/bifrost/core/providers/anthropic"
	"github.com/maximhq/bifrost/core/schemas"
)

var kimiOptions = RequestOptions{DefaultEffort: effortHigh, ToolResultImages: true, KeepThinking: true}

func TestStream_Scenarios(t *testing.T) {
	for _, s := range scenarios() {
		t.Run(s.name, func(t *testing.T) {
			msg, events, err := runStream(t, glmOptions, stringFrames(s.events))
			if s.pushErr != nil {
				if !errors.Is(err, s.pushErr) {
					t.Fatalf("error = %v, want %v", err, s.pushErr)
				}
				return
			}
			if s.finishErr != nil && !errors.Is(err, s.finishErr) {
				t.Fatalf("Finish = %v, want %v", err, s.finishErr)
			}
			if s.finishErr == nil && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := blockTypes(msg); !slices.Equal(got, s.blocks) {
				t.Fatalf("blocks = %v, want %v", got, s.blocks)
			}
			assertBlockStarts(t, events)
			if s.finishErr != nil {
				return
			}
			if string(msg.StopReason) != s.stop {
				t.Errorf("stop_reason = %q, want %q", msg.StopReason, s.stop)
			}
			if u := msg.Usage; u.InputTokens != s.in || u.OutputTokens != s.out || u.CacheReadInputTokens != s.read || u.CacheCreationInputTokens != s.write {
				t.Errorf("usage = in %d out %d read %d write %d, want in %d out %d read %d write %d",
					u.InputTokens, u.OutputTokens, u.CacheReadInputTokens, u.CacheCreationInputTokens, s.in, s.out, s.read, s.write)
			}
		})
	}
}

// Claude Code needs content blocks numbered from 0 without gaps.
func assertBlockStarts(t *testing.T, events []anthropic.MessageStreamEventUnion) {
	t.Helper()
	next := int64(0)
	for _, ev := range events {
		if ev.Type == "content_block_start" {
			if ev.Index != next {
				t.Errorf("content_block_start index = %d, want %d", ev.Index, next)
			}
			next++
		}
	}
}

func TestStream_ScenarioContent(t *testing.T) {
	byName := map[string]scenario{}
	for _, s := range scenarios() {
		byName[s.name[:strings.Index(s.name, " ")]] = s
	}
	t.Run("T2 blocks", func(t *testing.T) {
		msg, _, err := runStream(t, glmOptions, stringFrames(byName["T2"].events))
		if err != nil {
			t.Fatal(err)
		}
		if msg.Content[0].Thinking != "The user wants ls." || msg.Content[1].Text != "Running ls." {
			t.Errorf("thinking %q, text %q", msg.Content[0].Thinking, msg.Content[1].Text)
		}
		for i, want := range []struct{ id, name, input string }{{"call_1", "Bash", `{"command":"ls"}`}, {"call_2", "Read", `{"file_path":"a.go"}`}} {
			b := msg.Content[2+i]
			if b.ID != want.id || b.Name != want.name || string(b.Input) != want.input {
				t.Errorf("tool_use %d = %s %s %s", i, b.ID, b.Name, b.Input)
			}
		}
	})
	t.Run("T3 summary becomes thinking", func(t *testing.T) {
		msg, _, err := runStream(t, glmOptions, stringFrames(byName["T3"].events))
		if err != nil {
			t.Fatal(err)
		}
		if msg.Content[0].Thinking != "plan: run ls" {
			t.Errorf("thinking = %q", msg.Content[0].Thinking)
		}
	})
	t.Run("T9 empty text block", func(t *testing.T) {
		msg, _, err := runStream(t, glmOptions, stringFrames(byName["T9"].events))
		if err != nil {
			t.Fatal(err)
		}
		if msg.Content[0].Text != "" {
			t.Errorf("text = %q, want empty", msg.Content[0].Text)
		}
	})
	t.Run("T6 error names the upstream message", func(t *testing.T) {
		_, _, err := runStream(t, glmOptions, stringFrames(byName["T6"].events))
		if err == nil || !strings.Contains(err.Error(), "boom") {
			t.Errorf("error = %v, want the upstream message", err)
		}
	})
}

func project(msg *anthropic.Message) string {
	var parts []string
	for _, b := range msg.Content {
		switch b.Type {
		case "thinking":
			parts = append(parts, "thinking:"+b.Thinking)
		case "tool_use":
			parts = append(parts, fmt.Sprintf("tool_use:%s:%s:%s", b.ID, b.Name, b.Input))
		default:
			parts = append(parts, b.Type+":"+b.Text)
		}
	}
	u := msg.Usage
	return fmt.Sprintf("%v stop=%s in=%d out=%d read=%d write=%d", parts, msg.StopReason, u.InputTokens, u.OutputTokens, u.CacheReadInputTokens, u.CacheCreationInputTokens)
}

func nonStreamMessage(t *testing.T, terminalEvent string) *anthropic.Message {
	t.Helper()
	var env struct {
		Response json.RawMessage `json:"response"`
	}
	if err := json.Unmarshal([]byte(terminalEvent), &env); err != nil {
		t.Fatalf("terminal event: %v", err)
	}
	var resp schemas.BifrostResponsesResponse
	if err := schemas.Unmarshal(env.Response, &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	ctx := schemas.NewBifrostContext(context.Background(), schemas.NoDeadline)
	defer ctx.Cancel()
	ctx.SetValue(schemas.BifrostContextKeyIntegrationType, integrationAnthropic)
	body, err := schemas.Marshal(anthropicbf.ToAnthropicResponsesResponse(ctx, &resp))
	if err != nil {
		t.Fatalf("encode message: %v", err)
	}
	var msg anthropic.Message
	if err = json.Unmarshal(body, &msg); err != nil {
		t.Fatalf("decode message: %v", err)
	}
	return &msg
}

// The stream's Accumulate result must equal what a non-stream call returns.
func TestStream_EqualsNonStream(t *testing.T) {
	for _, s := range scenarios() {
		if s.pushErr != nil || s.finishErr != nil {
			continue
		}
		t.Run(s.name, func(t *testing.T) {
			streamed, _, err := runStream(t, glmOptions, stringFrames(s.events))
			if err != nil {
				t.Fatal(err)
			}
			nonStream := project(nonStreamMessage(t, s.events[len(s.events)-1]))
			if s.nonStream != "" {
				if nonStream != s.nonStream {
					t.Errorf("non-stream projection = %s\nwant the recorded difference %s", nonStream, s.nonStream)
				}
				return
			}
			if got := project(streamed); got != nonStream {
				t.Errorf("stream and non-stream differ\nstream:     %s\nnon-stream: %s", got, nonStream)
			}
		})
	}
}

func TestStream_AliasRestore(t *testing.T) {
	original := strings.Repeat("a", 100)
	conv, _, wire := convert(t, toolRequest(original), glmOptions)
	alias := toolNames(wire)[0]
	item := fmt.Sprintf(`{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":%q,"arguments":"{}"}`, alias)
	frames := cat([]string{created()}, funcCall(0, "fc_1", "call_1", alias, `{}`), []string{terminal("completed", "", item, usageJSON(10, 4, 0, 0))})

	msg, events, err := streamThrough(t, conv, stringFrames(frames))
	if err != nil {
		t.Fatal(err)
	}
	if msg.Content[0].Name != original {
		t.Errorf("tool_use name = %q, want the client's name", msg.Content[0].Name)
	}
	for _, ev := range events {
		if ev.Type == "content_block_start" && !strings.Contains(ev.RawJSON(), `"name":"`+original+`"`) {
			t.Errorf("content_block_start raw JSON has the alias: %s", ev.RawJSON())
		}
	}
}

func TestStream_KeepThinking(t *testing.T) {
	byName := map[string]scenario{}
	for _, s := range scenarios() {
		byName[s.name[:strings.Index(s.name, " ")]] = s
	}
	tests := []struct {
		scenario string
		keep     []string
		drop     []string
	}{
		{"T2", []string{"thinking", "text", "tool_use", "tool_use"}, []string{"text", "tool_use", "tool_use"}},
		{"T3", []string{"thinking", "redacted_thinking", "text"}, []string{"text"}},
		{"T11", []string{"thinking"}, []string{"text"}},
	}
	for _, tc := range tests {
		t.Run(tc.scenario, func(t *testing.T) {
			frames := stringFrames(byName[tc.scenario].events)

			keepOpt := glmOptions
			keepOpt.KeepThinking = true
			msg, _, err := runStream(t, keepOpt, frames)
			if err != nil || !slices.Equal(blockTypes(msg), tc.keep) {
				t.Fatalf("KeepThinking on: blocks %v, error %v, want %v", blockTypes(msg), err, tc.keep)
			}

			dropOpt := glmOptions
			dropOpt.KeepThinking = false
			msg, events, err := runStream(t, dropOpt, frames)
			if err != nil || !slices.Equal(blockTypes(msg), tc.drop) {
				t.Fatalf("KeepThinking off: blocks %v, error %v, want %v", blockTypes(msg), err, tc.drop)
			}
			assertBlockStarts(t, events)
			for _, ev := range events {
				if ev.Type == "content_block_delta" && (ev.Delta.Type == "thinking_delta" || ev.Delta.Type == "signature_delta") {
					t.Errorf("a %s event reached the client with KeepThinking off", ev.Delta.Type)
				}
			}
		})
	}
}

func TestStream_KeepThinkingOffKeepsToolCalls(t *testing.T) {
	frames := stringFrames(scenarios()[1].events)
	opt := glmOptions
	opt.KeepThinking = false
	msg, _, err := runStream(t, opt, frames)
	if err != nil {
		t.Fatal(err)
	}
	if msg.Content[1].ID != "call_1" || string(msg.Content[1].Input) != `{"command":"ls"}` ||
		msg.Content[2].ID != "call_2" || string(msg.Content[2].Input) != `{"file_path":"a.go"}` {
		t.Errorf("tool calls after renumbering: %s %s / %s %s", msg.Content[1].ID, msg.Content[1].Input, msg.Content[2].ID, msg.Content[2].Input)
	}
}

func frameText(t *testing.T, frames [][]byte, typ string) string {
	t.Helper()
	for _, f := range frames {
		var ev struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(f, &ev); err == nil && ev.Type == typ {
			return ev.Text
		}
	}
	t.Fatalf("no %s frame in the recording", typ)
	return ""
}

// Real Kimi K3.1 streams. Kimi names its reasoning events
// response.reasoning.delta and response.reasoning.done.
func TestStream_KimiRecorded(t *testing.T) {
	tests := []struct {
		file                 string
		in, out, read, write int64
	}{
		{"kimi_k3_1_hello_stream.sse", 87, 189, 0, 0},
		{"kimi_k3_1_glue_stream.sse", 7, 105, 0, 387},
	}
	for _, tc := range tests {
		t.Run(tc.file, func(t *testing.T) {
			frames := sseFrames(t, tc.file)
			msg, events, err := runStream(t, kimiOptions, frames)
			if err != nil {
				t.Fatal(err)
			}
			if got := blockTypes(msg); !slices.Equal(got, []string{"thinking", "text"}) {
				t.Fatalf("blocks = %v, want thinking and text", got)
			}
			assertBlockStarts(t, events)

			wantThinking, wantText := frameText(t, frames, "response.reasoning.done"), frameText(t, frames, "response.output_text.done")
			if wantThinking == "" || wantText == "" {
				t.Fatalf("recording has no reasoning or no text")
			}
			if msg.Content[0].Thinking != wantThinking || msg.Content[1].Text != wantText {
				t.Errorf("thinking %q, text %q\nwant thinking %q, text %q", msg.Content[0].Thinking, msg.Content[1].Text, wantThinking, wantText)
			}
			if msg.StopReason != "end_turn" {
				t.Errorf("stop_reason = %q", msg.StopReason)
			}
			if u := msg.Usage; u.InputTokens != tc.in || u.OutputTokens != tc.out || u.CacheReadInputTokens != tc.read || u.CacheCreationInputTokens != tc.write {
				t.Errorf("usage = in %d out %d read %d write %d", u.InputTokens, u.OutputTokens, u.CacheReadInputTokens, u.CacheCreationInputTokens)
			}

			// The non-stream handler writes the raw JSON of the accumulated message.
			var raw struct {
				Content []struct {
					Type     string `json:"type"`
					Thinking string `json:"thinking"`
					Text     string `json:"text"`
				} `json:"content"`
			}
			if err = json.Unmarshal([]byte(msg.RawJSON()), &raw); err != nil || len(raw.Content) != 2 ||
				raw.Content[0].Thinking != wantThinking || raw.Content[1].Text != wantText {
				t.Errorf("raw message JSON = %s (error %v)", msg.RawJSON(), err)
			}

			dropOpt := kimiOptions
			dropOpt.KeepThinking = false
			msg, _, err = runStream(t, dropOpt, frames)
			if err != nil || !slices.Equal(blockTypes(msg), []string{"text"}) || msg.Content[0].Text != wantText {
				t.Errorf("KeepThinking off: blocks %v, error %v", blockTypes(msg), err)
			}
		})
	}
}

// Without the rename rule bifrost v1.16.0 drops Kimi's reasoning deltas and the
// thinking block reaches Claude Code empty.
func TestStream_KimiNeedsEventAliases(t *testing.T) {
	saved := eventAliases
	eventAliases = nil
	t.Cleanup(func() { eventAliases = saved })

	msg, _, err := runStream(t, kimiOptions, sseFrames(t, "kimi_k3_1_hello_stream.sse"))
	if err != nil {
		t.Fatal(err)
	}
	if len(msg.Content) == 0 || msg.Content[0].Type != "thinking" || msg.Content[0].Thinking != "" {
		t.Errorf("without the rule the thinking block should be empty, got %+v", msg.Content)
	}
}

func TestDecodeEvent_ReasoningAliases(t *testing.T) {
	tests := []struct {
		raw  string
		want schemas.ResponsesStreamResponseType
	}{
		{`{"type":"response.reasoning.delta","delta":"I","item_id":"rs_1","output_index":0,"content_index":0,"sequence_number":3}`, schemas.ResponsesStreamResponseTypeReasoningTextDelta},
		{`{"type":"response.reasoning.done","text":"I","item_id":"rs_1","output_index":0,"content_index":0,"sequence_number":4}`, schemas.ResponsesStreamResponseTypeReasoningTextDone},
		{`{"type":"response.reasoning_text.delta","delta":"I","item_id":"rs_1","output_index":0,"content_index":0}`, schemas.ResponsesStreamResponseTypeReasoningTextDelta},
	}
	for _, tc := range tests {
		r, err := decodeEvent([]byte(tc.raw))
		if err != nil || r.Type != tc.want {
			t.Errorf("decodeEvent(%s) = %v, %v; want type %s", tc.raw, r, err, tc.want)
		}
	}
	if r, _ := decodeEvent([]byte(tests[0].raw)); r.Delta == nil || *r.Delta != "I" || r.ItemID == nil {
		t.Errorf("delta fields were lost: %+v", r)
	}
}

func TestStream_UndecodableEvent(t *testing.T) {
	conv, _, _ := convert(t, requestMap(t), glmOptions)
	_, err := NewStreamAdapter(conv).Push([]byte(`{"type":`))
	if !errors.Is(err, ErrUpstream) {
		t.Errorf("error = %v, want ErrUpstream", err)
	}
}
