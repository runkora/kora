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

// Pass -cpu 1,6 to compare concurrent conversions of the same 256 blocks.
func BenchmarkParallelToolHistory(b *testing.B) {
	var p anthropic.MessageNewParams
	if err := json.Unmarshal([]byte(`{"model":"m","max_tokens":512,"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"a","name":"lookup","input":{"index":42}},{"type":"tool_use","id":"b","name":"lookup","input":{"index":123}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"ok"},{"type":"tool_result","tool_use_id":"b","content":"ok"}]}]}`), &p); err != nil {
		b.Fatal(err)
	}
	pair := p.Messages
	for range 63 {
		p.Messages = append(p.Messages, pair...)
	}
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			q, err := messagesResponsesRequest(p)
			if err != nil || len(q.Input.OfInputItemList) != 256 || cap(q.Input.OfInputItemList) != 256 {
				b.Errorf("translation len=%d cap=%d err=%v", len(q.Input.OfInputItemList), cap(q.Input.OfInputItemList), err)
				return
			}
		}
	})
}
