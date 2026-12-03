package koramcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/clients/korajson"
	"github.com/runkora/kora/backend/internal/platform/logging"
	mcpkit "github.com/runkora/kora/backend/internal/platform/mcp"
)

// pagingBackend serves events 1..n like the real endpoint: after_seq and limit,
// next_seq, has_more. Odd events are tool_use with a big input, even ones are
// tool_result with a 28 KB content.
func pagingBackend(n int) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		after, _ := strconv.Atoi(r.URL.Query().Get("after_seq"))
		limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
		if err != nil || limit <= 0 {
			limit = 50
		}
		var evs []map[string]any
		for seq := after + 1; seq <= n; seq++ {
			if len(evs) == limit {
				break
			}
			ev := map[string]any{"sequence_no": seq, "created_at": "2026-12-02T08:00:00Z"}
			if seq%2 == 1 {
				ev["event_type"] = "tool_use"
				ev["payload"] = map[string]any{"id": "t", "name": "Bash", "input": map[string]any{"command": strings.Repeat("c", 5000)}}
			} else {
				ev["event_type"] = "tool_result"
				ev["payload"] = map[string]any{"tool_use_id": "t", "content": strings.Repeat("r", 28_000)}
			}
			evs = append(evs, ev)
		}
		next := after
		if len(evs) > 0 {
			next = evs[len(evs)-1]["sequence_no"].(int)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"events": evs, "next_seq": next, "has_more": next < n})
	}))
}

func runEventTool(t *testing.T, backend *httptest.Server, tool string, args map[string]any) (string, bool) {
	t.Helper()
	srv := NewServer(Backends{Agents: backend.URL}, korajson.NewClient(logging.NewLogger()), testBrand)
	gw := httptest.NewServer(mcpkit.NewController("/mcp", srv).Handler())
	t.Cleanup(gw.Close)
	call := mcpCaller(t, gw.URL)
	call("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "t", "version": "0"}})
	resp := call("tools/call", map[string]any{"name": tool, "arguments": args})
	result, _ := resp["result"].(map[string]any)
	text, _ := asSlice(result["content"])[0].(map[string]any)["text"].(string)
	isErr, _ := result["isError"].(bool)
	return text, isErr
}

func TestRunsEventsPagesUnderCapWithoutLosingEvents(t *testing.T) {
	backend := pagingBackend(30)
	defer backend.Close()
	var seen []int
	after := 0
	for pages := 0; pages < 100; pages++ {
		text, isErr := runEventTool(t, backend, "runs.events", map[string]any{"run_id": "run-1", "after_seq": after})
		if isErr {
			t.Fatal(text)
		}
		if len(text) >= maxResponseBytes {
			t.Fatalf("page is %d bytes, at the cap", len(text))
		}
		var page struct {
			Events []struct {
				SequenceNo int `json:"sequence_no"`
			} `json:"events"`
			NextSeq int  `json:"next_seq"`
			HasMore bool `json:"has_more"`
		}
		if err := json.Unmarshal([]byte(text), &page); err != nil {
			t.Fatalf("page is not JSON: %v", err)
		}
		for _, e := range page.Events {
			seen = append(seen, e.SequenceNo)
		}
		if page.NextSeq <= after {
			t.Fatalf("next_seq %d did not advance past %d", page.NextSeq, after)
		}
		after = page.NextSeq
		if !page.HasMore {
			break
		}
	}
	if len(seen) != 30 {
		t.Fatalf("paging saw %d events, want 30: %v", len(seen), seen)
	}
	for i, s := range seen {
		if s != i+1 {
			t.Fatalf("events out of order or lost: %v", seen)
		}
	}
}

func TestRunsEventsTruncatesLongPayloads(t *testing.T) {
	backend := pagingBackend(2)
	defer backend.Close()
	text, _ := runEventTool(t, backend, "runs.events", map[string]any{"run_id": "run-1"})
	if !strings.Contains(text, "original 28000 bytes") || !strings.Contains(text, "original 5000 bytes") {
		t.Errorf("long payloads not truncated with their size: %.300s", text)
	}
}

func TestRunsEventsFiltersByType(t *testing.T) {
	backend := pagingBackend(6)
	defer backend.Close()
	text, _ := runEventTool(t, backend, "runs.events", map[string]any{"run_id": "run-1", "limit": 4, "event_types": "tool_use"})
	var page struct {
		Events []struct {
			SequenceNo int    `json:"sequence_no"`
			EventType  string `json:"event_type"`
		} `json:"events"`
		NextSeq int  `json:"next_seq"`
		HasMore bool `json:"has_more"`
	}
	if err := json.Unmarshal([]byte(text), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Events) != 2 || page.Events[0].SequenceNo != 1 || page.Events[1].SequenceNo != 3 {
		t.Errorf("filtered events = %+v, want sequence 1 and 3", page.Events)
	}
	for _, e := range page.Events {
		if e.EventType != "tool_use" {
			t.Errorf("event %d is %s", e.SequenceNo, e.EventType)
		}
	}
	if page.NextSeq != 4 || !page.HasMore {
		t.Errorf("next_seq %d has_more %v, want 4 and true (advances over the unfiltered page)", page.NextSeq, page.HasMore)
	}
}

func TestRunsEventsFlattensAndDedupes(t *testing.T) {
	body := json.RawMessage(`{"events":[
	 {"sequence_no":1,"event_type":"tool_result","payload":{"content":[{"type":"text","text":"hello"}]}},
	 {"sequence_no":2,"event_type":"human_message","payload":{"content":"hi","sender":{"id":"u1","type":"user","name":"Ann"},"event":{"verb":"commented","quote":"hi"}}}],"next_seq":2,"has_more":false}`)
	out, err := shapeRunEvents(body, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, `"content":"hello"`) {
		t.Errorf("tool_result content not a plain string: %s", s)
	}
	if strings.Count(s, `"hi"`) != 1 {
		t.Errorf("human_message text kept more than once: %s", s)
	}
	if !strings.Contains(s, `"name":"Ann"`) || !strings.Contains(s, `"verb":"commented"`) {
		t.Errorf("sender or event lost: %s", s)
	}
}

func TestRunsEventGet(t *testing.T) {
	backend := pagingBackend(3)
	defer backend.Close()
	text, isErr := runEventTool(t, backend, "runs.event_get", map[string]any{"run_id": "run-1", "sequence_no": 2})
	if isErr {
		t.Fatal(text)
	}
	if text == "" || len(text) >= maxResponseBytes {
		t.Fatalf("unexpected size %d", len(text))
	}
	// 28 KB is over the cap, so the result is a valid JSON envelope with a slice.
	var first struct {
		Truncated  bool   `json:"truncated"`
		Total      int    `json:"total_bytes"`
		NextOffset *int   `json:"next_offset"`
		EventJSON  string `json:"event_json"`
	}
	if err := json.Unmarshal([]byte(text), &first); err != nil || !first.Truncated || first.NextOffset == nil {
		t.Fatalf("over-cap event is not a valid chunk envelope (%v): %.200s", err, text)
	}
	// Reading every slice reassembles the whole event as valid JSON.
	joined, offset := first.EventJSON, *first.NextOffset
	for offset >= 0 {
		text, isErr = runEventTool(t, backend, "runs.event_get", map[string]any{"run_id": "run-1", "sequence_no": 2, "offset": offset})
		if isErr || len(text) >= maxResponseBytes {
			t.Fatalf("slice at %d: error %v, %d bytes", offset, isErr, len(text))
		}
		var c struct {
			NextOffset *int   `json:"next_offset"`
			EventJSON  string `json:"event_json"`
		}
		if err := json.Unmarshal([]byte(text), &c); err != nil {
			t.Fatalf("slice at %d is not valid JSON: %v", offset, err)
		}
		joined += c.EventJSON
		offset = -1
		if c.NextOffset != nil {
			offset = *c.NextOffset
		}
	}
	if len(joined) != first.Total || !json.Valid([]byte(joined)) {
		t.Errorf("joined slices are %d bytes (want %d), valid JSON %v", len(joined), first.Total, json.Valid([]byte(joined)))
	}

	text, isErr = runEventTool(t, backend, "runs.event_get", map[string]any{"run_id": "run-1", "sequence_no": 99})
	if !isErr || !strings.Contains(text, "event not found") {
		t.Errorf("missing sequence = %q (isError %v), want an event not found error", text, isErr)
	}
}

func TestRunsEventGetReturnsSmallEventWhole(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"events":[{"sequence_no":7,"event_type":"tool_result","payload":{"content":"` + strings.Repeat("x", 10_000) + `"}}],"next_seq":7,"has_more":true}`))
	}))
	defer backend.Close()
	text, isErr := runEventTool(t, backend, "runs.event_get", map[string]any{"run_id": "run-1", "sequence_no": 7})
	if isErr || !strings.Contains(text, strings.Repeat("x", 10_000)) {
		t.Errorf("event not returned whole: error %v, %d bytes", isErr, len(text))
	}
}

func TestRunsEventsBoundsOversizedFirstEventAndKeepsNumbers(t *testing.T) {
	many := make([]string, 40)
	for i := range many {
		many[i] = strings.Repeat("y", 1000)
	}
	b, _ := json.Marshal(map[string]any{"events": []any{
		map[string]any{"sequence_no": 1, "event_type": "message_complete", "payload": map[string]any{"parts": many}},
	}, "next_seq": 1, "has_more": false})
	out, err := shapeRunEvents(b, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) >= maxResponseBytes || !strings.Contains(string(out), "runs.event_get") {
		t.Errorf("oversized first event not bounded: %d bytes", len(out))
	}
	out, _ = shapeRunEvents(json.RawMessage(`{"events":[{"sequence_no":1,"event_type":"tool_use","payload":{"n":9007199254740993}}],"next_seq":1}`), 0, nil)
	if !strings.Contains(string(out), "9007199254740993") {
		t.Errorf("large integer not preserved: %s", out)
	}
}
