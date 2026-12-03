package koramcp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	// eventPayloadLimit is the longest tool_use or tool_result string that
	// runs.events returns whole. Longer ones are cut with a marker holding the
	// original size; runs.event_get returns the event untruncated.
	eventPayloadLimit = 2048
	// eventTextLimit bounds a string in any other event, so one long message
	// cannot fill a page.
	eventTextLimit = 8192
	// eventsPageBudget is the most bytes of events runs.events returns, leaving
	// room under the response cap for the page envelope.
	eventsPageBudget = maxResponseBytes - 1_000
)

// runEventsPage is the backend's page of run events.
type runEventsPage struct {
	Events  []map[string]json.RawMessage `json:"events"`
	NextSeq int64                        `json:"next_seq"`
	HasMore bool                         `json:"has_more"`
}

// shapeRunEvents turns a backend events page into the compact page runs.events
// returns: long payload strings cut, duplicated human_message text kept once, the
// page held under eventsPageBudget by dropping trailing events, and next_seq and
// has_more set so paging from next_seq loses nothing. eventTypes, when set, keeps
// only events of those types; next_seq still advances over the unfiltered page.
func shapeRunEvents(body json.RawMessage, afterSeq int64, eventTypes []string) (json.RawMessage, error) {
	var page runEventsPage
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, fmt.Errorf("decode run events: %w", err)
	}
	want := map[string]bool{}
	for _, t := range eventTypes {
		want[t] = true
	}
	nextSeq, hasMore := afterSeq, page.HasMore
	kept := make([]map[string]json.RawMessage, 0, len(page.Events))
	size := 0
	for i, ev := range page.Events {
		typ := jsonString(ev["event_type"])
		shaped, err := shapeEvent(ev, typ)
		if err != nil {
			return nil, err
		}
		// A page always keeps its first event, so paging cannot stall.
		if size+len(shaped.raw) > eventsPageBudget && i > 0 {
			hasMore = true
			break
		}
		size += len(shaped.raw) + 1
		nextSeq = shaped.seq
		if len(want) == 0 || want[typ] {
			kept = append(kept, shaped.event)
		}
	}
	return json.Marshal(map[string]any{"events": kept, "next_seq": nextSeq, "has_more": hasMore})
}

type shapedEvent struct {
	event map[string]json.RawMessage
	raw   []byte
	seq   int64
}

func shapeEvent(ev map[string]json.RawMessage, typ string) (shapedEvent, error) {
	out := make(map[string]json.RawMessage, len(ev))
	for k, v := range ev {
		out[k] = v
	}
	var seq int64
	_ = json.Unmarshal(ev["sequence_no"], &seq)
	if p, ok := ev["payload"]; ok && len(p) > 0 {
		var v any
		dec := json.NewDecoder(bytes.NewReader(p))
		dec.UseNumber() // keep large integers exact, as runs.event_get returns them
		if err := dec.Decode(&v); err == nil {
			limit := eventTextLimit
			if typ == "tool_use" || typ == "tool_result" {
				limit = eventPayloadLimit
			}
			if typ == "tool_result" {
				v = flattenToolResult(v)
			}
			if typ == "human_message" {
				v = dedupeStrings(v)
			}
			if b, err := json.Marshal(cutStrings(v, limit)); err == nil {
				out["payload"] = b
			}
		}
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return shapedEvent{}, err
	}
	if len(raw) > eventsPageBudget {
		// Many long strings can still add up past the page. Replace the payload
		// with a marker so the page stays valid JSON.
		out["payload"], _ = json.Marshal(map[string]any{
			"truncated": true,
			"note":      fmt.Sprintf("payload omitted: event is %d bytes; call runs.event_get for the full event", len(raw)),
		})
		if raw, err = json.Marshal(out); err != nil {
			return shapedEvent{}, err
		}
	}
	return shapedEvent{event: out, raw: raw, seq: seq}, nil
}

// cutStrings truncates every string in v longer than limit bytes.
func cutStrings(v any, limit int) any {
	switch t := v.(type) {
	case string:
		return truncateString(t, limit)
	case []any:
		for i := range t {
			t[i] = cutStrings(t[i], limit)
		}
	case map[string]any:
		for k := range t {
			t[k] = cutStrings(t[k], limit)
		}
	}
	return v
}

// flattenToolResult makes tool_result.content a plain string: a content that is
// an array of text blocks or another JSON value is rendered as text.
func flattenToolResult(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	switch c := m["content"].(type) {
	case nil, string:
	case []any:
		var parts []string
		for _, el := range c {
			if blk, ok := el.(map[string]any); ok {
				if s, ok := blk["text"].(string); ok {
					parts = append(parts, s)
					continue
				}
			}
			b, _ := json.Marshal(el)
			parts = append(parts, string(b))
		}
		m["content"] = strings.Join(parts, "\n")
	default:
		b, _ := json.Marshal(c)
		m["content"] = string(b)
	}
	return m
}

// dedupeStrings drops event.quote from a human_message when it repeats the
// message content, so a message that an integration quoted back appears once.
// A human_message payload holds content, sender and event; only the event's
// quote can repeat the content.
func dedupeStrings(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	content, _ := m["content"].(string)
	if ev, ok := m["event"].(map[string]any); ok && content != "" {
		if q, ok := ev["quote"].(string); ok && q == content {
			delete(ev, "quote")
		}
	}
	return m
}

// eventChunkBudget is the most bytes of an event that runs.event_get returns in
// one call, leaving room under the response cap for the envelope.
const eventChunkBudget = maxResponseBytes - 1_000

// chunkEvent returns the event as valid JSON within the response cap. An event
// that fits is returned whole. A larger one is returned as an envelope holding
// a slice of its payload JSON text from offset, with next_offset (null on the
// last slice) so the caller reads the rest by calling again with that offset.
func chunkEvent(ev map[string]json.RawMessage, offset int) (json.RawMessage, error) {
	whole, err := json.Marshal(ev)
	if err != nil {
		return nil, err
	}
	if offset == 0 && len(whole) <= eventChunkBudget {
		return whole, nil
	}
	text := string(whole)
	if offset < 0 || offset > len(text) {
		return nil, fmt.Errorf("offset %d is outside the event, which is %d bytes", offset, len(text))
	}
	for offset < len(text) && !utf8.RuneStart(text[offset]) {
		offset++
	}
	size := eventChunkBudget / 2
	for {
		chunk := cutOnRune(text[offset:], size)
		var next any
		if offset+len(chunk) < len(text) {
			next = offset + len(chunk)
		}
		out, err := json.Marshal(map[string]any{
			"sequence_no": jsonNumber(ev["sequence_no"]),
			"event_type":  jsonString(ev["event_type"]),
			"truncated":   true,
			"total_bytes": len(text),
			"offset":      offset,
			"next_offset": next,
			"event_json":  chunk,
			"how_to_read": "event_json is a slice of the event's JSON text; join the slices in order, or call again with offset = next_offset",
		})
		if err != nil {
			return nil, err
		}
		if len(out) <= eventChunkBudget || size <= 1_000 {
			return out, nil
		}
		size = size * 3 / 4
	}
}

func jsonNumber(raw json.RawMessage) any {
	var n json.Number
	_ = json.Unmarshal(raw, &n)
	return n
}

func jsonString(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

// splitList splits a comma-separated list, dropping blanks.
func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
