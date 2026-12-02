package bifrostbridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"

	anthropic "github.com/anthropics/anthropic-sdk-go"
)

func asMap(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("want a JSON object, got %T (%v)", v, v)
	}
	return m
}

func TestOpen_ClaudeCodeGolden(t *testing.T) {
	useLookup(t, testLookup)
	conv, body, wire := convert(t, requestMap(t), glmOptions)

	checkGolden(t, "request_claude_code.golden.json", prettyJSON(t, body))

	if wire["model"] != modelGLM {
		t.Errorf("model = %v", wire["model"])
	}
	for _, key := range []string{"user", "prompt_cache_key", "prompt_cache_options", "stop", "stop_sequences", "include"} {
		if _, ok := wire[key]; ok {
			t.Errorf("wire body has %q", key)
		}
	}
	if wire["max_output_tokens"] != float64(131072) {
		t.Errorf("max_output_tokens = %v, want the cap 131072", wire["max_output_tokens"])
	}
	if got := asMap(t, wire["reasoning"])["effort"]; got != "low" {
		t.Errorf("effort = %v, want low (thinking disabled)", got)
	}
	if names := toolNames(wire); len(names) != 2 || names[0] != "Bash" || names[1] == longTool || len(names[1]) > 64 {
		t.Errorf("tool names = %v, want Bash and a short alias", names)
	}
	if len(conv.Dropped) != 1 || conv.Dropped[0] != "web_search" {
		t.Errorf("Dropped = %v, want [web_search]", conv.Dropped)
	}
}

func TestOpen_ClaudeCodeInput(t *testing.T) {
	useLookup(t, testLookup)
	_, _, wire := convert(t, requestMap(t), glmOptions)

	in := items(wire)
	var kinds []string
	for _, it := range in {
		kind := fmt.Sprint(it["type"])
		if it["role"] == "system" {
			kind = "system"
		}
		kinds = append(kinds, kind)
	}
	want := []string{"system", "message", "function_call", "function_call", "function_call_output", "function_call_output", "message"}
	if strings.Join(kinds, ",") != strings.Join(want, ",") {
		t.Fatalf("input item types = %v, want %v", kinds, want)
	}

	system := list(in[0]["content"])
	if len(system) != 1 {
		t.Fatalf("system parts = %d, want 1 (the billing block is stripped)", len(system))
	}
	if text := asMap(t, system[0])["text"]; text != "You are Claude Code." {
		t.Errorf("system text = %v", text)
	}

	for _, it := range in {
		if _, ok := it["id"]; ok {
			t.Errorf("item %v carries an id", it["type"])
		}
	}
	for _, it := range itemsOfType(wire, "function_call_output") {
		if _, ok := it["status"]; ok {
			t.Errorf("function_call_output carries a status")
		}
	}
	outputs := itemsOfType(wire, "function_call_output")
	if outputs[0]["output"] != "Error: permission denied" {
		t.Errorf("error result = %v", outputs[0]["output"])
	}
	if raw := fmt.Sprint(outputs[1]["output"]); !strings.Contains(raw, imageNotice) || strings.Contains(raw, "input_image") {
		t.Errorf("image result = %s, want the text notice", raw)
	}
	if got := countBreakpoints(wire); got != 3 {
		t.Errorf("prompt_cache_breakpoint markers = %d, want 3", got)
	}
}

func TestOpen_EffortFromThinking(t *testing.T) {
	useLookup(t, testLookup)
	enabled := func(budget int) map[string]any {
		return map[string]any{"type": "enabled", "budget_tokens": budget}
	}
	tests := []struct {
		name          string
		thinking      map[string]any
		defaultEffort string
		want          string
	}{
		{"budget 1024", enabled(1024), "", "low"},
		{"budget 1792", enabled(1792), "", "low"},
		{"budget 1793", enabled(1793), "", "medium"},
		{"budget 2000", enabled(2000), "", "medium"},
		{"budget 2867", enabled(2867), "", "medium"},
		{"budget 2868", enabled(2868), "", "high"},
		{"budget 4096", enabled(4096), "", "high"},
		{"budget 31999", enabled(31999), "", "high"},
		{"adaptive", map[string]any{"type": "adaptive"}, "", "high"},
		{"disabled", map[string]any{"type": "disabled"}, "", "low"},
		{"absent with the empty default", nil, "", "high"},
		{"absent with the model default", nil, "medium", "medium"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := requestMap(t)
			if tc.thinking == nil {
				delete(m, "thinking")
			} else {
				m["thinking"] = tc.thinking
			}
			opt := glmOptions
			opt.DefaultEffort = tc.defaultEffort
			_, _, wire := convert(t, m, opt)
			if got := asMap(t, wire["reasoning"])["effort"]; got != tc.want {
				t.Errorf("effort = %v, want %s", got, tc.want)
			}
		})
	}
}

func TestOpen_MaxOutputCap(t *testing.T) {
	tests := []struct {
		name      string
		maxTokens int
		cap       int
		want      float64
	}{
		{"above the cap", 200000, 131072, 131072},
		{"below the cap", 1000, 131072, 1000},
		{"no cap", 200000, 0, 200000},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := requestMap(t)
			m["max_tokens"] = tc.maxTokens
			opt := glmOptions
			opt.MaxOutputTokens = tc.cap
			_, _, wire := convert(t, m, opt)
			if wire["max_output_tokens"] != tc.want {
				t.Errorf("max_output_tokens = %v, want %v", wire["max_output_tokens"], tc.want)
			}
		})
	}
}

func TestOpen_StoreAlwaysFalse(t *testing.T) {
	for _, opt := range []RequestOptions{{}, glmOptions} {
		_, _, wire := convert(t, requestMap(t), opt)
		if store, ok := wire["store"]; !ok || store != false {
			t.Errorf("store = %v, want false", store)
		}
	}
}

func TestOpen_UserAndCacheKey(t *testing.T) {
	uuid := "123e4567-e89b-12d3-a456-426614174000"
	ids := map[string]string{
		"159 characters": "user_" + strings.Repeat("a", 64) + "_account_" + uuid + "_session_" + uuid,
		"64 characters":  strings.Repeat("b", 64),
		"65 characters":  strings.Repeat("c", 65),
		"no metadata":    "",
	}
	derived := strings.Repeat("d", 64)
	for name, id := range ids {
		for _, key := range []string{"", derived} {
			t.Run(fmt.Sprintf("%s, key %q", name, key), func(t *testing.T) {
				m := requestMap(t)
				if id == "" {
					delete(m, "metadata")
				} else {
					m["metadata"] = map[string]any{"user_id": id}
				}
				opt := glmOptions
				opt.CacheKey = key
				_, _, wire := convert(t, m, opt)

				if _, ok := wire["user"]; ok {
					t.Errorf("wire body has user")
				}
				got, has := wire["prompt_cache_key"]
				switch {
				case key == "" && has:
					t.Errorf("prompt_cache_key = %v, want none", got)
				case key != "" && got != key:
					t.Errorf("prompt_cache_key = %v, want the derived key", got)
				}
				sum := sha256.Sum256([]byte(id))
				if id != "" && (got == id || got == hex.EncodeToString(sum[:])) {
					t.Errorf("prompt_cache_key is the client id or its hash")
				}
			})
		}
	}
}

func TestOpen_PromptCacheOptions(t *testing.T) {
	_, _, wire := convert(t, requestMap(t), glmOptions)
	if _, ok := wire["prompt_cache_options"]; ok {
		t.Errorf("default request has prompt_cache_options")
	}
	opt := glmOptions
	opt.ExplicitCache = true
	_, _, wire = convert(t, requestMap(t), opt)
	options := asMap(t, wire["prompt_cache_options"])
	if options["mode"] != "explicit" {
		t.Errorf("prompt_cache_options = %v, want mode explicit", options)
	}
}

func TestOpen_DropsServerTools(t *testing.T) {
	m := requestMap(t)
	m["tools"] = []any{map[string]any{"type": "web_search_20250305", "name": "web_search", "max_uses": 3}}
	m["tool_choice"] = map[string]any{"type": "any"}
	conv, _, wire := convert(t, m, glmOptions)

	if _, ok := wire["tools"]; ok {
		t.Errorf("tools = %v, want none", wire["tools"])
	}
	if _, ok := wire["tool_choice"]; ok {
		t.Errorf("tool_choice = %v, want none when no tool is left", wire["tool_choice"])
	}
	if len(conv.Dropped) != 1 || conv.Dropped[0] != "web_search" {
		t.Errorf("Dropped = %v", conv.Dropped)
	}
}

// Bedrock rejects a stop field on the Responses API with a 400.
func TestOpen_NoStopField(t *testing.T) {
	m := requestMap(t)
	m["stop_sequences"] = []any{"END"}
	_, _, wire := convert(t, m, glmOptions)
	for _, key := range []string{"stop", "stop_sequences"} {
		if _, ok := wire[key]; ok {
			t.Errorf("wire body has %q", key)
		}
	}
}

func TestOpen_ToolResultImages(t *testing.T) {
	tests := []struct {
		name        string
		passthrough bool
	}{
		{"text only model gets a notice", false},
		{"image model gets the image", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			opt := glmOptions
			opt.ToolResultImages = tc.passthrough
			_, _, wire := convert(t, requestMap(t), opt)
			raw := fmt.Sprint(itemsOfType(wire, "function_call_output")[1]["output"])
			if got := strings.Contains(raw, "input_image"); got != tc.passthrough {
				t.Errorf("input_image present = %v, want %v: %s", got, tc.passthrough, raw)
			}
			if got := strings.Contains(raw, imageNotice); got == tc.passthrough {
				t.Errorf("notice present = %v, want %v: %s", got, !tc.passthrough, raw)
			}
		})
	}
}

func TestPrefixError(t *testing.T) {
	image := map[string]any{"type": "image"}
	tests := []struct {
		name    string
		content any
		want    string
	}{
		{"string", "denied", "Error: denied"},
		{"first text part", []any{map[string]any{"type": "text", "text": "denied"}}, "Error: denied"},
		{"first part is not text", []any{image}, "Error:"},
		{"empty list", []any{}, "Error:"},
		{"no content", nil, "Error:"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			result := map[string]any{"type": "tool_result", "is_error": true}
			if tc.content != nil {
				result["content"] = tc.content
			}
			prefixError(result)
			var got string
			switch c := result["content"].(type) {
			case string:
				got = c
			case []any:
				got = fmt.Sprint(asMap(t, c[0])["text"])
			}
			if got != tc.want {
				t.Errorf("content = %q, want %q", got, tc.want)
			}
		})
	}
}

func replayRequest(t *testing.T) map[string]any {
	t.Helper()
	return requestMap(t)
}

func TestOpen_ReplayThinking(t *testing.T) {
	_, _, wire := convert(t, replayRequest(t), glmOptions)
	if got := itemsOfType(wire, "reasoning"); len(got) != 0 {
		t.Errorf("default request has %d reasoning items, want none", len(got))
	}

	opt := glmOptions
	opt.ReplayThinking = true
	_, _, wire = convert(t, replayRequest(t), opt)
	in := items(wire)
	if in[1]["type"] != "message" || in[2]["type"] != "reasoning" || in[3]["type"] != "function_call" {
		t.Fatalf("reasoning item is not before the assistant items: %v", in)
	}
	reasoning := in[2]
	content := list(reasoning["content"])
	if len(content) != 1 || asMap(t, content[0])["type"] != "reasoning_text" || asMap(t, content[0])["text"] != "plan" {
		t.Errorf("reasoning content = %v", reasoning["content"])
	}
	if id, _ := reasoning["id"].(string); !strings.HasPrefix(id, "rs_") {
		t.Errorf("reasoning id = %v", reasoning["id"])
	}
	if summary, ok := reasoning["summary"].([]any); !ok || len(summary) != 0 {
		t.Errorf("reasoning summary = %v, want []", reasoning["summary"])
	}

	_, body1, _ := convert(t, replayRequest(t), opt)
	_, body2, _ := convert(t, replayRequest(t), opt)
	if string(body1) != string(body2) {
		t.Errorf("two conversions of one request differ, so the prompt prefix would not cache")
	}
}

// An assistant message with only a thinking block makes no item, so the runs
// no longer line up with the messages and replay is skipped.
func TestOpen_ReplayThinkingSkipsMismatch(t *testing.T) {
	m := replayRequest(t)
	messages := list(m["messages"])
	extra := []any{
		map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "thinking", "thinking": "only", "signature": "x"}}},
		map[string]any{"role": "user", "content": "again"},
	}
	m["messages"] = append(append([]any{messages[0]}, extra...), messages[1:]...)

	opt := glmOptions
	opt.ReplayThinking = true
	_, _, wire := convert(t, m, opt)
	if got := itemsOfType(wire, "reasoning"); len(got) != 0 {
		t.Errorf("reasoning items = %d, want none when the runs do not match", len(got))
	}
}

func TestOpen_WrapsErrConversion(t *testing.T) {
	params := anthropic.MessageNewParams{
		Model:     modelGLM,
		MaxTokens: 10,
		Messages:  []anthropic.MessageParam{anthropic.NewAssistantMessage(anthropic.NewToolUseBlock("toolu_1", make(chan int), "Bash"))},
	}
	conv, body, err := Open(context.Background(), params, glmOptions)
	if err == nil {
		conv.Close()
		t.Fatalf("Open succeeded with %s", body)
	}
	if !errors.Is(err, ErrConversion) {
		t.Errorf("error %v does not wrap ErrConversion", err)
	}
}

func TestConversion_CloseTwice(t *testing.T) {
	conv, _, err := Open(context.Background(), paramsFrom(t, requestMap(t)), glmOptions)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	conv.Close()
	conv.Close()
}
