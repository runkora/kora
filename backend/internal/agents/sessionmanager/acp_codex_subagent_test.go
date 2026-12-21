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

// A call from one child records only that child's spawn. A second child's task
// that arrives after it still reaches the second spawn.
func TestCodexSubagent_OtherChildCallKeepsTheSpawnHeld(t *testing.T) {
	const second = "sess-1:subagent:thr-2"
	task := "second task"
	spawns, _ := runSubagentStream(t, func(a *fakeACPAgent) {
		subAnnounce(a)
		a.notify("session/update", map[string]any{"sessionId": "sess-1", "update": map[string]any{"sessionUpdate": "subagent_update", "sessionId": second}})
		subChildCall(a)
		a.notify("session/update", map[string]any{"sessionId": "sess-1", "update": map[string]any{
			"sessionUpdate": "session_message", "messageId": "m2", "senderSessionId": "sess-1", "recipientSessionId": second,
			"content": []map[string]string{{"type": "text", "text": task}},
		}})
	})
	if len(spawns) != 2 || spawns[0].ID != subChild || spawnPromptOf(t, spawns[0]) != "" || spawns[1].ID != second || spawnPromptOf(t, spawns[1]) != task {
		t.Fatalf("spawns = %+v", spawns)
	}
}

// An update to a call of the run's own keeps a spawn held for its task.
func TestCodexSubagent_RootUpdateKeepsTheSpawnHeld(t *testing.T) {
	task := "the task"
	spawns, _ := runSubagentStream(t, func(a *fakeACPAgent) {
		a.notify("session/update", map[string]any{"sessionId": "sess-1", "update": map[string]any{"sessionUpdate": "tool_call", "toolCallId": "r1", "kind": "execute", "title": "x", "status": "in_progress", "rawInput": map[string]string{"command": "x"}}})
		subAnnounce(a)
		a.notify("session/update", map[string]any{"sessionId": "sess-1", "update": map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "r1", "status": "completed"}})
		subMessage(a, "m1", &task)
	})
	if len(spawns) != 1 || spawnPromptOf(t, spawns[0]) != task {
		t.Fatalf("spawns = %+v", spawns)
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
