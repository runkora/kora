package bifrostbridge

import (
	"fmt"
	"strings"
)

const scenarioModel = "us.zai.glm-5.3"

func created() string {
	return `{"type":"response.created","sequence_number":0,"response":{"id":"resp_1","object":"response","created_at":1764000000,"status":"in_progress","model":"` + scenarioModel + `","output":[]}}`
}

func usageJSON(in, out, cached, written int) string {
	return fmt.Sprintf(`"usage":{"input_tokens":%d,"input_tokens_details":{"cached_tokens":%d,"cache_write_tokens":%d},"output_tokens":%d,"output_tokens_details":{"reasoning_tokens":7},"total_tokens":%d}`, in, cached, written, out, in+out)
}

func terminal(kind, incompleteReason, items, usage string) string {
	incomplete := ""
	if incompleteReason != "" {
		incomplete = fmt.Sprintf(`,"incomplete_details":{"reason":%q}`, incompleteReason)
	}
	return fmt.Sprintf(`{"type":"response.%s","sequence_number":99,"response":{"id":"resp_1","object":"response","created_at":1764000000,"status":%q,"model":%q%s,"output":[%s],%s}}`,
		kind, kind, scenarioModel, incomplete, items, usage)
}

const reasoningItemAdded = `{"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"id":"rs_1","type":"reasoning","status":"in_progress","summary":[]}}`

func textStream(parts ...string) []string {
	events := []string{
		`{"type":"response.output_item.added","sequence_number":10,"output_index":1,"item":{"id":"msg_1","type":"message","status":"in_progress","role":"assistant","content":[]}}`,
		`{"type":"response.content_part.added","sequence_number":11,"output_index":1,"content_index":0,"item_id":"msg_1","part":{"type":"output_text","text":"","annotations":[]}}`,
	}
	for i, p := range parts {
		events = append(events, fmt.Sprintf(`{"type":"response.output_text.delta","sequence_number":%d,"output_index":1,"content_index":0,"item_id":"msg_1","delta":%q}`, 12+i, p))
	}
	full := strings.Join(parts, "")
	return append(events,
		fmt.Sprintf(`{"type":"response.output_text.done","sequence_number":30,"output_index":1,"content_index":0,"item_id":"msg_1","text":%q}`, full),
		fmt.Sprintf(`{"type":"response.content_part.done","sequence_number":31,"output_index":1,"content_index":0,"item_id":"msg_1","part":{"type":"output_text","text":%q,"annotations":[]}}`, full),
		fmt.Sprintf(`{"type":"response.output_item.done","sequence_number":32,"output_index":1,"item":{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":%q,"annotations":[]}]}}`, full))
}

func reasoningText(parts ...string) []string {
	events := []string{reasoningItemAdded}
	for i, p := range parts {
		events = append(events, fmt.Sprintf(`{"type":"response.reasoning_text.delta","sequence_number":%d,"output_index":0,"content_index":0,"item_id":"rs_1","delta":%q}`, 2+i, p))
	}
	full := strings.Join(parts, "")
	return append(events,
		fmt.Sprintf(`{"type":"response.reasoning_text.done","sequence_number":8,"output_index":0,"content_index":0,"item_id":"rs_1","text":%q}`, full),
		fmt.Sprintf(`{"type":"response.output_item.done","sequence_number":9,"output_index":0,"item":{"id":"rs_1","type":"reasoning","status":"completed","summary":[],"content":[{"type":"reasoning_text","text":%q}]}}`, full))
}

func reasoningSummary(parts ...string) []string {
	events := []string{
		reasoningItemAdded,
		`{"type":"response.reasoning_summary_part.added","sequence_number":2,"output_index":0,"item_id":"rs_1","summary_index":0,"part":{"type":"summary_text","text":""}}`,
	}
	for i, p := range parts {
		events = append(events, fmt.Sprintf(`{"type":"response.reasoning_summary_text.delta","sequence_number":%d,"output_index":0,"item_id":"rs_1","summary_index":0,"delta":%q}`, 3+i, p))
	}
	full := strings.Join(parts, "")
	return append(events,
		fmt.Sprintf(`{"type":"response.reasoning_summary_text.done","sequence_number":8,"output_index":0,"item_id":"rs_1","summary_index":0,"text":%q}`, full),
		fmt.Sprintf(`{"type":"response.output_item.done","sequence_number":9,"output_index":0,"item":{"id":"rs_1","type":"reasoning","status":"completed","summary":[{"type":"summary_text","text":%q}],"encrypted_content":"ZW5jLWJsb2I="}}`, full))
}

func funcCall(idx int, id, callID, name string, argParts ...string) []string {
	events := []string{fmt.Sprintf(`{"type":"response.output_item.added","sequence_number":%d,"output_index":%d,"item":{"id":%q,"type":"function_call","status":"in_progress","call_id":%q,"name":%q,"arguments":""}}`, 40+idx, idx, id, callID, name)}
	for i, p := range argParts {
		events = append(events, fmt.Sprintf(`{"type":"response.function_call_arguments.delta","sequence_number":%d,"output_index":%d,"item_id":%q,"delta":%q}`, 50+idx*10+i, idx, id, p))
	}
	full := strings.Join(argParts, "")
	return append(events,
		fmt.Sprintf(`{"type":"response.function_call_arguments.done","sequence_number":%d,"output_index":%d,"item_id":%q,"arguments":%q}`, 70+idx, idx, id, full),
		fmt.Sprintf(`{"type":"response.output_item.done","sequence_number":%d,"output_index":%d,"item":{"id":%q,"type":"function_call","status":"completed","call_id":%q,"name":%q,"arguments":%q}}`, 80+idx, idx, id, callID, name, full))
}

func cat(parts ...[]string) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

const (
	itemReasoning         = `{"id":"rs_1","type":"reasoning","status":"completed","summary":[],"content":[{"type":"reasoning_text","text":"The user wants ls."}]}`
	itemMessage           = `{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"Running ls.","annotations":[]}]}`
	itemBash              = `{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"Bash","arguments":"{\"command\":\"ls\"}"}`
	itemRead              = `{"id":"fc_2","type":"function_call","status":"completed","call_id":"call_2","name":"Read","arguments":"{\"file_path\":\"a.go\"}"}`
	itemReasoningSummary  = `{"id":"rs_1","type":"reasoning","status":"completed","summary":[{"type":"summary_text","text":"plan: run ls"}],"encrypted_content":"ZW5jLWJsb2I="}`
	itemMessageOK         = `{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"ok","annotations":[]}]}`
	itemReasoningThinking = `{"id":"rs_1","type":"reasoning","status":"completed","summary":[],"content":[{"type":"reasoning_text","text":"thinking"}]}`
)

type scenario struct {
	name                 string
	events               []string
	blocks               []string
	stop                 string
	in, out, read, write int64
	pushErr, finishErr   error
	// nonStream is the projection of the message that bifrost's non-stream
	// converter makes for the terminal response, when it differs from the stream
	// result on purpose or by a bifrost quirk. Empty means they are equal.
	nonStream string
}

func completeText(in, out, cached, written int) string {
	return terminal("completed", "", `{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"Hello","annotations":[]}]}`, usageJSON(in, out, cached, written))
}

func scenarios() []scenario {
	return []scenario{
		{
			name:   "T1 text only, cached 40 written 10",
			events: cat([]string{created()}, textStream("Hel", "lo"), []string{completeText(100, 5, 40, 10)}),
			blocks: []string{"text"}, stop: "end_turn", in: 50, out: 5, read: 40, write: 10,
		},
		{
			name: "T2 reasoning_text, text and two tool calls",
			events: cat([]string{created()}, reasoningText("The user ", "wants ls."), textStream("Running ", "ls."),
				funcCall(2, "fc_1", "call_1", "Bash", `{"comm`, `and":"ls"}`), funcCall(3, "fc_2", "call_2", "Read", `{"file_path":"a.go"}`),
				[]string{terminal("completed", "", strings.Join([]string{itemReasoning, itemMessage, itemBash, itemRead}, ","), usageJSON(120, 40, 64, 0))}),
			blocks: []string{"thinking", "text", "tool_use", "tool_use"}, stop: "tool_use", in: 56, out: 40, read: 64,
		},
		{
			name: "T3 reasoning summary with encrypted content",
			events: cat([]string{created()}, reasoningSummary("plan: ", "run ls"), textStream("ok"),
				[]string{terminal("completed", "", itemReasoningSummary+","+itemMessageOK, usageJSON(50, 10, 0, 0))}),
			blocks: []string{"thinking", "redacted_thinking", "text"}, stop: "end_turn", in: 50, out: 10,
		},
		{
			name: "T4 incomplete max_output_tokens",
			events: cat([]string{created()}, textStream("partial"),
				[]string{terminal("incomplete", "max_output_tokens", `{"id":"msg_1","type":"message","status":"incomplete","role":"assistant","content":[{"type":"output_text","text":"partial","annotations":[]}]}`, usageJSON(50, 8192, 0, 0))}),
			blocks: []string{"text"}, stop: "max_tokens", in: 50, out: 8192,
		},
		{
			name: "T5 incomplete content_filter",
			events: cat([]string{created()}, textStream("x"),
				[]string{terminal("incomplete", "content_filter", `{"id":"msg_1","type":"message","status":"incomplete","role":"assistant","content":[{"type":"output_text","text":"x","annotations":[]}]}`, usageJSON(50, 3, 0, 0))}),
			blocks: []string{"text"}, stop: "refusal", in: 50, out: 3,
		},
		{
			name: "T6 response.failed in the middle",
			events: cat([]string{created()}, textStream("par"),
				[]string{`{"type":"response.failed","sequence_number":50,"response":{"id":"resp_1","object":"response","status":"failed","model":"` + scenarioModel + `","error":{"code":"server_error","message":"boom"},"output":[]}}`}),
			pushErr: ErrUpstream,
		},
		{
			name:    "T7 error event",
			events:  cat([]string{created()}, []string{`{"type":"error","sequence_number":3,"code":"rate_limit_exceeded","message":"Too many requests","param":null}`}),
			pushErr: ErrUpstream,
		},
		{
			name:      "T8 no terminal event",
			events:    cat([]string{created()}, textStream("part")),
			blocks:    []string{"text"},
			finishErr: ErrTruncated,
		},
		{
			name:   "T9 empty output",
			events: cat([]string{created()}, []string{terminal("completed", "", "", usageJSON(10, 0, 0, 0))}),
			blocks: []string{"text"}, stop: "end_turn", in: 10,
			// The stream gets one empty text block, which Claude Code needs.
			nonStream: "[] stop=end_turn in=10 out=0 read=0 write=0",
		},
		{
			name: "T10 tool call only",
			events: cat([]string{created()}, funcCall(0, "fc_1", "call_1", "Bash", `{"command":"ls"}`),
				[]string{terminal("completed", "", itemBash, usageJSON(10, 4, 0, 0))}),
			blocks: []string{"tool_use"}, stop: "tool_use", in: 10, out: 4,
		},
		{
			name: "T11 reasoning only, out of tokens",
			events: cat([]string{created()}, reasoningText("thinking"),
				[]string{terminal("incomplete", "max_output_tokens", itemReasoningThinking, usageJSON(20, 64, 0, 0))}),
			blocks: []string{"thinking"}, stop: "max_tokens", in: 20, out: 64,
			// bifrost's non-stream converter drops a response whose only output is a
			// reasoning item. The bridge always streams, so the client gets the thinking block.
			nonStream: "[] stop=max_tokens in=20 out=64 read=0 write=0",
		},
	}
}
