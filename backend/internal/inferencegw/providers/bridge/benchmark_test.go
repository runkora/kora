package bridge

import (
	"encoding/json"
	"testing"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	"github.com/openai/openai-go/v3/responses"
)

const bridgeHistory = `{"model":"m","max_tokens":32000,"thinking":{"type":"adaptive"},"output_config":{"effort":"high"},
 "system":[{"type":"text","text":"rules","cache_control":{"type":"ephemeral"}}],
 "messages":[{"role":"user","content":[{"type":"text","text":"ping"}]},
 {"role":"system","content":[{"type":"text","text":"context"}]},
 {"role":"assistant","content":[{"type":"tool_use","id":"call_a","name":"lookup","input":{"id":9007199254740993}}]},
 {"role":"user","content":[{"type":"tool_result","tool_use_id":"call_a","content":"found"}]}],
 "tools":[{"name":"lookup","input_schema":{"type":"object","properties":{"id":{"type":"integer"}}}}]}`

const bridgeReply = `{"model":"m","id":"r","status":"completed","output":[
 {"type":"message","role":"assistant","content":[{"type":"output_text","text":"checking"}]},
 {"type":"function_call","name":"read","call_id":"a","arguments":"{\"key\":9007199254740993}"},
 {"type":"function_call","name":"read","call_id":"b","arguments":"{}"}],
 "usage":{"input_tokens":15,"input_tokens_details":{"cached_tokens":10},"output_tokens":7}}`

func BenchmarkBridge(b *testing.B) {
	var p anthropic.MessageNewParams
	var r responses.Response
	if err := json.Unmarshal([]byte(bridgeHistory), &p); err != nil {
		b.Fatal(err)
	}
	if err := json.Unmarshal([]byte(bridgeReply), &r); err != nil {
		b.Fatal(err)
	}
	q, err := messagesRequest(p)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("MessagesChat", func(b *testing.B) {
		for b.Loop() {
			if _, err := messagesRequest(p); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("ChatResponses", func(b *testing.B) {
		for b.Loop() {
			if _, err := chatRequest(q); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("MessagesResponses", func(b *testing.B) {
		for b.Loop() {
			if _, err := messagesResponsesRequest(p); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("ResponseChat", func(b *testing.B) {
		for b.Loop() {
			if _, err := responseChat(&r); err != nil {
				b.Fatal(err)
			}
		}
	})
}
