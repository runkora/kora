package bifrostbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	"github.com/maximhq/bifrost/core/schemas"
)

var update = flag.Bool("update", false, "rewrite the golden files")

const (
	modelGLM  = "us.zai.glm-5.3"
	longTool  = "mcp__server__a_very_long_tool_name_that_exceeds_the_sixty_four_character_wire_limit_x"
	noBreaker = "test.no-breakpoint"
)

var glmOptions = RequestOptions{MaxOutputTokens: 131072, DefaultEffort: effortHigh, MaxToolNameLen: 64, KeepThinking: true}

func testLookup(model string) (bool, bool) {
	switch strings.TrimPrefix(strings.TrimPrefix(model, "us."), "global.") {
	case "zai.glm-5.3":
		return true, true
	case noBreaker:
		return false, true
	}
	return false, false
}

// useLookup installs a process-wide resolver, so callers must not run in parallel.
func useLookup(t *testing.T, lookup Lookup) {
	t.Helper()
	schemas.SetCapabilityResolver(capabilityResolver(lookup))
	t.Cleanup(func() { schemas.SetCapabilityResolver(nil) })
}

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	return b
}

func requestMap(t *testing.T) map[string]any {
	t.Helper()
	m, err := decodeObject(readTestdata(t, "request_claude_code.json"))
	if err != nil {
		t.Fatalf("decode request fixture: %v", err)
	}
	return m
}

func paramsFrom(t *testing.T, m map[string]any) anthropic.MessageNewParams {
	t.Helper()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("encode request: %v", err)
	}
	var p anthropic.MessageNewParams
	if err = p.UnmarshalJSON(raw); err != nil {
		t.Fatalf("decode params: %v", err)
	}
	return p
}

func convert(t *testing.T, m map[string]any, opt RequestOptions) (*Conversion, []byte, map[string]any) {
	t.Helper()
	conv, body, err := Open(context.Background(), paramsFrom(t, m), opt)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(conv.Close)
	var decoded map[string]any
	if err = json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("wire body is not JSON: %v\n%s", err, body)
	}
	return conv, body, decoded
}

func items(body map[string]any) []map[string]any {
	var out []map[string]any
	for _, it := range list(body["input"]) {
		if o, ok := it.(map[string]any); ok {
			out = append(out, o)
		}
	}
	return out
}

func itemsOfType(body map[string]any, typ string) []map[string]any {
	var out []map[string]any
	for _, it := range items(body) {
		if it["type"] == typ {
			out = append(out, it)
		}
	}
	return out
}

func toolNames(body map[string]any) []string {
	var names []string
	for _, tool := range list(body["tools"]) {
		if o, ok := tool.(map[string]any); ok {
			names = append(names, fmt.Sprint(o["name"]))
		}
	}
	return names
}

func countBreakpoints(v any) int {
	switch x := v.(type) {
	case map[string]any:
		n := 0
		for k, child := range x {
			if k == "prompt_cache_breakpoint" {
				n++
				continue
			}
			n += countBreakpoints(child)
		}
		return n
	case []any:
		n := 0
		for _, child := range x {
			n += countBreakpoints(child)
		}
		return n
	}
	return 0
}

func prettyJSON(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		t.Fatalf("indent: %v", err)
	}
	buf.WriteByte('\n')
	return buf.Bytes()
}

func checkGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden (run with -update to create it): %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from the golden file (run with -update to refresh)\n got: %s\nwant: %s", name, got, want)
	}
}

func sseFrames(t *testing.T, name string) [][]byte {
	t.Helper()
	var frames [][]byte
	for block := range bytes.SplitSeq(readTestdata(t, name), []byte("\n\n")) {
		for line := range bytes.SplitSeq(block, []byte("\n")) {
			data, ok := bytes.CutPrefix(line, []byte("data: "))
			if ok && string(data) != "[DONE]" {
				frames = append(frames, data)
			}
		}
	}
	return frames
}

func stringFrames(events []string) [][]byte {
	frames := make([][]byte, len(events))
	for i, e := range events {
		frames[i] = []byte(e)
	}
	return frames
}

func runStream(t *testing.T, opt RequestOptions, frames [][]byte) (*anthropic.Message, []anthropic.MessageStreamEventUnion, error) {
	t.Helper()
	conv, _, _ := convert(t, requestMap(t), opt)
	return streamThrough(t, conv, frames)
}

func streamThrough(t *testing.T, conv *Conversion, frames [][]byte) (*anthropic.Message, []anthropic.MessageStreamEventUnion, error) {
	t.Helper()
	adapter := NewStreamAdapter(conv)
	var msg anthropic.Message
	var events []anthropic.MessageStreamEventUnion
	for i, frame := range frames {
		out, err := adapter.Push(frame)
		if err != nil {
			return &msg, events, err
		}
		for _, ev := range out {
			if err = msg.Accumulate(ev); err != nil {
				t.Fatalf("Accumulate frame %d: %v", i, err)
			}
			events = append(events, ev)
		}
	}
	return &msg, events, adapter.Finish()
}

func blockTypes(msg *anthropic.Message) []string {
	types := make([]string, len(msg.Content))
	for i, b := range msg.Content {
		types[i] = b.Type
	}
	return types
}
