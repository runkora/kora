package sessionmanager

import (
	"encoding/json"
	"strings"
	"testing"
)

const subChild = "sess-1:subagent:thr-1"

func subAnnounce(a *fakeACPAgent) {
	a.notify("session/update", map[string]any{"sessionId": "sess-1", "update": map[string]any{"sessionUpdate": "subagent_update", "sessionId": subChild}})
}

// subMessage is the sender's view of a task, as codex-acp 2.13.0 sends it.
func subMessage(a *fakeACPAgent, id string, text *string) {
	u := map[string]any{"sessionUpdate": "session_message", "messageId": id, "senderSessionId": "sess-1", "recipientSessionId": subChild}
	if text != nil {
		u["content"] = []map[string]string{{"type": "text", "text": *text}}
	}
	a.notify("session/update", map[string]any{"sessionId": "sess-1", "update": u})
}

func subChildCall(a *fakeACPAgent) {
	a.notify("session/update", map[string]any{"sessionId": subChild, "update": map[string]any{"sessionUpdate": "tool_call", "toolCallId": "c1", "kind": "execute", "title": "x", "status": "in_progress", "rawInput": map[string]string{"command": "x"}}})
}

// runSubagentStream runs one turn whose stream is play and returns the spawn
// calls it recorded, with the events in order.
func runSubagentStream(t *testing.T, play func(a *fakeACPAgent)) ([]ToolUsePayload, []Event) {
	t.Helper()
	a := newFakeACPAgent(t)
	a.onRequest["session/prompt"] = func(a *fakeACPAgent, id, _ json.RawMessage) {
		play(a)
		a.respond(id, map[string]any{"stopReason": "end_turn"})
	}
	r := startACP(t, a, testCodexProfile(), nil)
	prompt(t, r, "go")
	evs := eventsUntilStop(t, r)
	var spawns []ToolUsePayload
	for _, ev := range evs {
		if ev.Type == EventTypeToolUse {
			if u := payloadOf[ToolUsePayload](t, ev); u.Name == "spawnAgent" {
				spawns = append(spawns, u)
			}
		}
	}
	return spawns, evs
}

func spawnPromptOf(t *testing.T, u ToolUsePayload) string {
	t.Helper()
	var in struct {
		Prompt string `json:"prompt"`
	}
	if err := json.Unmarshal(u.Input, &in); err != nil {
		t.Fatal(err)
	}
	return in.Prompt
}

func TestCodexSubagent_PromptFromSessionMessage(t *testing.T) {
	task := "Reply PONG"
	spawns, evs := runSubagentStream(t, func(a *fakeACPAgent) {
		subAnnounce(a)
		subMessage(a, "m1", &task)
		subChildCall(a)
	})
	if len(spawns) != 1 || spawnPromptOf(t, spawns[0]) != task {
		t.Fatalf("spawns = %+v", spawns)
	}
	if strings.Contains(string(spawns[0].Input), "role") {
		t.Errorf("input records a role: %s", spawns[0].Input)
	}
	wantTypes(t, evs[:3], EventTypeToolUse, EventTypeToolResult, EventTypeToolUse)
}

// Codex encrypts the task: the message has no content, so the spawn is recorded
// with an empty prompt at the next tool call.
func TestCodexSubagent_MessageWithoutContent(t *testing.T) {
	spawns, evs := runSubagentStream(t, func(a *fakeACPAgent) {
		subAnnounce(a)
		subMessage(a, "m1", nil)
		subChildCall(a)
	})
	if len(spawns) != 1 || spawnPromptOf(t, spawns[0]) != "" {
		t.Fatalf("spawns = %+v", spawns)
	}
	if evs[0].Type != EventTypeToolUse || evs[2].Type != EventTypeToolUse {
		t.Errorf("types = %v", typesOf(evs))
	}
}

// A later message to the child (sendInput) and the child's own view of the task
// or the link-back change nothing.
func TestCodexSubagent_OtherMessagesIgnored(t *testing.T) {
	first, second := "first", "second"
	spawns, _ := runSubagentStream(t, func(a *fakeACPAgent) {
		subAnnounce(a)
		a.notify("session/update", map[string]any{"sessionId": subChild, "update": map[string]any{"sessionUpdate": "session_message", "messageId": "m1", "senderSessionId": "sess-1", "recipientSessionId": subChild, "content": []map[string]string{{"type": "text", "text": "child view"}}}})
		a.notify("session/update", map[string]any{"sessionId": "sess-1", "update": map[string]any{"sessionUpdate": "session_message", "messageId": "m1", "recipientMessageId": "m2"}})
		subMessage(a, "m1", &first)
		subMessage(a, "m3", &second)
		subChildCall(a)
	})
	if len(spawns) != 1 || spawnPromptOf(t, spawns[0]) != first {
		t.Fatalf("spawns = %+v", spawns)
	}
}

// A message that arrives after the next tool call is dropped.
func TestCodexSubagent_LateMessageDropped(t *testing.T) {
	task := "late"
	spawns, _ := runSubagentStream(t, func(a *fakeACPAgent) {
		subAnnounce(a)
		subChildCall(a)
		subMessage(a, "m1", &task)
	})
	if len(spawns) != 1 || spawnPromptOf(t, spawns[0]) != "" {
		t.Fatalf("spawns = %+v", spawns)
	}
}

// A spawn still held when the turn ends is recorded before message_stop.
func TestCodexSubagent_FlushedAtEndOfTurn(t *testing.T) {
	spawns, _ := runSubagentStream(t, func(a *fakeACPAgent) { subAnnounce(a) })
	if len(spawns) != 1 {
		t.Fatalf("spawns = %+v", spawns)
	}
}

// Spawns held together are all recorded, in the order they were announced.
func TestCodexSubagent_ParallelSpawnsAllRecorded(t *testing.T) {
	children := []string{"sess-1:subagent:thr-1", "sess-1:subagent:thr-2", "sess-1:subagent:thr-3"}
	spawns, _ := runSubagentStream(t, func(a *fakeACPAgent) {
		for _, c := range children {
			a.notify("session/update", map[string]any{"sessionId": "sess-1", "update": map[string]any{"sessionUpdate": "subagent_update", "sessionId": c}})
		}
	})
	if len(spawns) != len(children) {
		t.Fatalf("spawns = %+v", spawns)
	}
	for i, c := range children {
		if spawns[i].ID != c {
			t.Errorf("spawn %d = %s, want %s", i, spawns[i].ID, c)
		}
	}
}

// A spawn still held when the adapter exits mid-turn is recorded before the
// stream closes.
func TestCodexSubagent_FlushedOnExit(t *testing.T) {
	a := newFakeACPAgent(t)
	a.onRequest["session/prompt"] = func(a *fakeACPAgent, _, _ json.RawMessage) {
		subAnnounce(a)
		a.exit()
	}
	r := startACP(t, a, testCodexProfile(), nil)
	prompt(t, r, "go")
	var spawns int
	for ev := range r.Events() {
		if ev.Type == EventTypeToolUse && payloadOf[ToolUsePayload](t, ev).ID == subChild {
			spawns++
		}
	}
	if spawns != 1 {
		t.Errorf("spawn records = %d, want 1", spawns)
	}
}

// Replaying the same lines records one spawn.
func TestCodexSubagent_RepeatedLinesRecordOnce(t *testing.T) {
	task := "once"
	spawns, _ := runSubagentStream(t, func(a *fakeACPAgent) {
		for range 2 {
			subAnnounce(a)
			subMessage(a, "m1", &task)
		}
		subChildCall(a)
	})
	if len(spawns) != 1 || spawnPromptOf(t, spawns[0]) != task {
		t.Fatalf("spawns = %+v", spawns)
	}
}

func TestACPLineFilter_SessionMessage(t *testing.T) {
	msg := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"session_message","messageId":"m"}}}` + "\n"
	chunk := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"session_message_chunk","messageId":"m"}}}` + "\n"
	plain := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk"}}}` + "\n"
	out, _ := runFilter(t, strings.NewReader(msg+chunk+plain), acpSDKMaxLine, maxAgentLineBytes)
	lines := strings.Split(out, "\n")[:3] // the filter appends an eof line
	if len(lines) != 3 || !strings.Contains(lines[0], `"method":"`+acpSessionMessageMethod+`"`) || lines[1]+"\n" != chunk || lines[2]+"\n" != plain {
		t.Errorf("filtered = %q", out)
	}
}

// The system prompt leads only the first prompt of a new session.
func TestCodexSystemPrompt_FirstPromptOnly(t *testing.T) {
	a := newFakeACPAgent(t)
	r := startACP(t, a, testCodexProfile(), nil)
	prompt(t, r, "one")
	eventsUntilStop(t, r)
	prompt(t, r, "two")
	eventsUntilStop(t, r)
	got := promptBlocks(t, a)
	if len(got) != 2 || strings.Join(got[0], "|") != "Be \"brief\".\nAlways.|one" || strings.Join(got[1], "|") != "two" {
		t.Errorf("prompts = %q", got)
	}
}

// A first prompt the adapter refuses leaves the system prompt for the next one.
func TestCodexSystemPrompt_KeptAfterFailedPrompt(t *testing.T) {
	a := newFakeACPAgent(t)
	failed := false
	a.onRequest["session/prompt"] = func(a *fakeACPAgent, id, _ json.RawMessage) {
		if !failed {
			failed = true
			a.respondErr(id, acpInternalErrorCode, "refused")
			return
		}
		a.respond(id, map[string]any{"stopReason": "end_turn"})
	}
	r := startACP(t, a, testCodexProfile(), nil)
	prompt(t, r, "one")
	eventsUntilStop(t, r)
	prompt(t, r, "two")
	eventsUntilStop(t, r)
	got := promptBlocks(t, a)
	if len(got) != 2 || strings.Join(got[0], "|") != "Be \"brief\".\nAlways.|one" || strings.Join(got[1], "|") != "Be \"brief\".\nAlways.|two" {
		t.Errorf("prompts = %q", got)
	}
}

func TestCodexSystemPrompt_QueuedMessageSingleBlock(t *testing.T) {
	a := newFakeACPAgent(t)
	release := make(chan struct{})
	a.onRequest["session/prompt"] = func(a *fakeACPAgent, id, _ json.RawMessage) {
		<-release
		a.respond(id, map[string]any{"stopReason": "end_turn"})
	}
	r := startACP(t, a, testCodexProfile(), nil)
	prompt(t, r, "one")
	a.waitMethod("session/prompt")
	prompt(t, r, "queued")
	close(release)
	eventsUntilStop(t, r)
	eventsUntilStop(t, r)
	got := promptBlocks(t, a)
	if len(got) != 2 || len(got[0]) != 2 || len(got[1]) != 1 || got[1][0] != "queued" {
		t.Errorf("prompts = %q", got)
	}
}

func TestCodexSystemPrompt_NotSentOnResume(t *testing.T) {
	a := newFakeACPAgent(t)
	a.caps = map[string]any{"sessionCapabilities": map[string]any{"resume": map[string]any{}}}
	r := startACP(t, a, testCodexProfile(), func(c *acpRunnerConfig) { c.ResumeSessionID = "sess-1" })
	prompt(t, r, "one")
	eventsUntilStop(t, r)
	if got := promptBlocks(t, a); len(got) != 1 || len(got[0]) != 1 || got[0][0] != "one" {
		t.Errorf("prompts = %q", got)
	}
}

func TestCodexSystemPrompt_EmptyIsOneBlock(t *testing.T) {
	a := newFakeACPAgent(t)
	p := testCodexProfile()
	p.cfg.SystemPrompt = ""
	r := startACP(t, a, p, nil)
	prompt(t, r, "one")
	eventsUntilStop(t, r)
	if got := promptBlocks(t, a); len(got) != 1 || len(got[0]) != 1 {
		t.Errorf("prompts = %q", got)
	}
}

func TestOtherProfilesSendNoPrefix(t *testing.T) {
	a := newFakeACPAgent(t)
	r := startACP(t, a, &fakeACPProfile{}, nil)
	prompt(t, r, "one")
	eventsUntilStop(t, r)
	if got := promptBlocks(t, a); len(got) != 1 || len(got[0]) != 1 || got[0][0] != "one" {
		t.Errorf("prompts = %q", got)
	}
}

// promptBlocks is the text of each block of every session/prompt the agent got.
func promptBlocks(t *testing.T, a *fakeACPAgent) [][]string {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	var out [][]string
	for _, m := range a.recv {
		if m.Method != "session/prompt" {
			continue
		}
		var p struct {
			Prompt []struct {
				Text string `json:"text"`
			} `json:"prompt"`
		}
		if err := json.Unmarshal(m.Params, &p); err != nil {
			t.Fatal(err)
		}
		var blocks []string
		for _, b := range p.Prompt {
			blocks = append(blocks, b.Text)
		}
		out = append(out, blocks)
	}
	return out
}
