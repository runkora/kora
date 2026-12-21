package sessionmanager

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	acp "github.com/coder/acp-go-sdk"
)

// acpProgressEvery spaces tool_progress events; adapters send an update for
// every chunk of streamed input or output.
const acpProgressEvery = 5 * time.Second

// acpMaxTurnMessages bounds the adapter messages kept for ClassifyError; the
// terminal error is among the latest.
const acpMaxTurnMessages = 64

type acpCallKey struct {
	parent, id string
}

type acpToolCall struct {
	skills     acpSkills
	claudeRead *SkillLoad
	location   string
	ambiguous  bool
	name       string
	title      string
	parent     string
	kind       acp.ToolKind
	input      any
	// output is streamed output a profile collects across updates.
	output     strings.Builder
	recorded   bool // tool_use emitted
	done       bool // tool_result emitted
	startedAt  time.Time
	progressAt time.Time
}

// acpTranslator turns ACP updates and prompt responses into kora events. The
// SDK's notification goroutine, the prompt goroutine and Start all use it, so
// its state is guarded by mu.
type acpTranslator struct {
	mu        sync.Mutex
	text      turnText
	thinking  strings.Builder
	tools     map[acpCallKey]*acpToolCall
	skills    acpSkills
	subagents map[string]bool // child sessions already recorded
	// pending holds spawn records until the task arrives; spawnOrder keeps their order.
	pending    map[string]func(prompt string) (acpToolView, string)
	spawnOrder []string
	root       string // the run's session; empty until it is open
	retries    int    // api_retry events this turn
	messages   []acpAdapterMessage
	replaying  bool
	emitFn     func(EventType, any)
	classify   func(acpTurnEnd) acpTurnVerdict
	hadText    bool // text_block recorded this turn
	view       func(*acpToolCall, acp.ToolCallUpdate) acpToolView
	now        func() time.Time
}

func newACPTranslator(emit func(EventType, any), classify func(acpTurnEnd) acpTurnVerdict) *acpTranslator {
	return &acpTranslator{tools: make(map[acpCallKey]*acpToolCall), subagents: make(map[string]bool), pending: make(map[string]func(string) (acpToolView, string)), emitFn: emit, classify: classify, view: acpDefaultToolView, now: time.Now}
}

// emit drops events while a session/load replays history already recorded.
func (t *acpTranslator) emit(typ EventType, payload any) {
	if !t.replaying {
		t.emitFn(typ, payload)
	}
}

func (t *acpTranslator) setReplaying(on bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.replaying = on
	if !on {
		t.text.Reset()
		t.thinking.Reset()
		t.tools = make(map[acpCallKey]*acpToolCall)
		t.messages = nil
		t.hadText = false
	}
}

// adapterMessage keeps msg for the turn's ClassifyError and emits its retry.
func (t *acpTranslator) adapterMessage(msg acpAdapterMessage, retry *APIRetryPayload) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.messages = append(t.messages, msg)
	if len(t.messages) > acpMaxTurnMessages {
		t.messages = t.messages[len(t.messages)-acpMaxTurnMessages:]
	}
	if retry != nil {
		t.retries++
		if retry.Attempt == 0 {
			retry.Attempt = t.retries
		}
		t.emit(EventTypeAPIRetry, *retry)
	}
}

// handleSessionUpdate translates an update and reports whether it was used. An
// announced child's calls nest and its text stays out; other sessions are dropped.
func (t *acpTranslator) handleSessionUpdate(u acp.SessionUpdate, session string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	parent := ""
	switch {
	case t.subagents[session]:
		parent = session
	case t.root != "" && session != t.root:
		return false
	}
	switch {
	case parent != "" && (u.AgentMessageChunk != nil || u.AgentThoughtChunk != nil):
	case u.AgentMessageChunk != nil:
		if c := u.AgentMessageChunk.Content.Text; c != nil {
			t.text.WriteString(c.Text)
			t.emit(EventTypeTextDelta, TextDeltaPayload{Delta: c.Text})
		}
	case u.AgentThoughtChunk != nil:
		if c := u.AgentThoughtChunk.Content.Text; c != nil {
			t.thinking.WriteString(c.Text)
			t.emit(EventTypeThinkingDelta, ThinkingDeltaPayload{Delta: c.Text})
		}
	case u.ToolCall != nil:
		t.flushBefore(parent, true)
		c := u.ToolCall
		status := c.Status
		if status == "" {
			status = acp.ToolCallStatusPending // the spec's default for a new call
		}
		t.toolCall(acp.ToolCallUpdate{
			ToolCallId: c.ToolCallId, Title: acp.PatchSet(c.Title), Kind: acp.PatchSet(c.Kind), Status: acp.PatchSet(status),
			RawInput: acpPatchIfSet(c.RawInput), RawOutput: acpPatchIfSet(c.RawOutput),
			Content: acpPatchIfSet(c.Content), Meta: acpPatchIfSet(c.Meta), Locations: acpPatchIfSet(c.Locations),
		}, parent, true)
	case u.ToolCallUpdate != nil:
		t.flushBefore(parent, false)
		c := u.ToolCallUpdate
		t.toolCall(acp.ToolCallUpdate{
			ToolCallId: c.ToolCallId, Title: c.Title, Kind: c.Kind, Status: c.Status,
			RawInput: c.RawInput, RawOutput: c.RawOutput, Content: c.Content, Meta: c.Meta, Locations: c.Locations,
		}, parent, false)
	}
	return true
}

func (t *acpTranslator) setRoot(session string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.root = session
}

func (t *acpTranslator) rootSession() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.root
}

// subagent marks a child session as a subagent at once, so its calls nest and
// its text stays out, and holds the spawn call it replaces, keyed by the child's
// session id, until spawnPrompt, the child's own first call, the next new call
// of the run's own, the end of the turn or the adapter's exit. A child is
// recorded once. While a session replays nothing is held or emitted.
func (t *acpTranslator) subagent(child string, view func(child, prompt string) (acpToolView, string)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.subagents[child] {
		return
	}
	t.subagents[child] = true
	t.flushText() // the spawn ends the text block when announced, as a call would
	if t.replaying {
		return
	}
	t.pending[child] = func(prompt string) (acpToolView, string) { return view(child, prompt) }
	t.spawnOrder = append(t.spawnOrder, child)
}

// spawnPrompt records a held spawn with the task it was given. The first task
// per child wins; one for a child that is not held is ignored.
func (t *acpTranslator) spawnPrompt(child, prompt string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.flushSpawn(child, prompt)
}

// flushBefore records the held spawns a call must follow. A child's call
// follows its own spawn, so it records that one. A new call of the run's own
// follows every spawn before it, so it records them all. An update to a call
// of the run's own records nothing: its call is already recorded, and holding
// the spawns keeps the window for their task open.
func (t *acpTranslator) flushBefore(parent string, initial bool) {
	switch {
	case parent != "":
		t.flushSpawn(parent, "")
	case initial:
		t.flushSpawns()
	}
}

// flushSpawns records every held spawn with an empty prompt, in spawn order.
// flushSpawn removes each child from spawnOrder, so the loop takes the head.
func (t *acpTranslator) flushSpawns() {
	for len(t.spawnOrder) > 0 {
		t.flushSpawn(t.spawnOrder[0], "")
	}
}

// endSpawns records every held spawn when the adapter exits mid-turn, so no
// spawn is lost with the process.
func (t *acpTranslator) endSpawns() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.flushSpawns()
}

func (t *acpTranslator) flushSpawn(child, prompt string) {
	build, ok := t.pending[child]
	if !ok {
		return
	}
	delete(t.pending, child)
	t.spawnOrder = slices.DeleteFunc(t.spawnOrder, func(c string) bool { return c == child })
	view, result := build(prompt)
	t.emitToolUse(child, &acpToolCall{startedAt: t.now(), done: true}, view)
	t.emit(EventTypeToolResult, newToolResult(child, result, false, ""))
}

// Claude can omit the parent on a later update. Recover it only for a
// unique call in the same session. ACP child sessions have their own IDs.
func (t *acpTranslator) callKey(parent, id string, initial bool, claude map[string]any) acpCallKey {
	if p, _ := claude["parentToolUseId"].(string); p != "" {
		parent = p
	}
	key := acpCallKey{parent, id}
	if parent != "" || initial || t.tools[key] != nil {
		return key
	}
	for k := range t.tools {
		if k.id == id && !t.subagents[k.parent] {
			if key.parent != "" {
				return acpCallKey{id: id}
			}
			key = k
		}
	}
	return key
}

// toolCall follows a tool call through its updates. Name, title and rawInput
// carry forward, since adapters stream the input over several updates after the
// pending one, and tool_use waits for the first update past pending that has a
// complete input (one the view does not mark streaming) or a running status.
func (t *acpTranslator) toolCall(u acp.ToolCallUpdate, parent string, initial bool) {
	id := string(u.ToolCallId)
	claude, _ := acpMeta(u)["claudeCode"].(map[string]any)
	key := t.callKey(parent, id, initial, claude)
	c, ok := t.tools[key]
	if !ok {
		c = &acpToolCall{startedAt: t.now(), parent: key.parent, skills: t.skills}
		t.tools[key] = c
	}
	if c.done {
		return
	}
	c.carry(u, claude)
	view := t.view(c, u)
	status, _ := u.Status.Value()
	if status == acp.ToolCallStatusPending {
		return
	}
	terminal := status == acp.ToolCallStatusCompleted || status == acp.ToolCallStatusFailed
	if !c.recorded {
		if !terminal && status != acp.ToolCallStatusInProgress && (c.input == nil || view.Streaming) {
			return
		}
		t.recordToolUse(id, c, view)
	}
	switch {
	case terminal:
		c.done = true
		result := newToolResult(id, view.Output, view.IsError || status == acp.ToolCallStatusFailed, c.parent)
		if !result.IsError && id != "" {
			result.SkillLoad = view.SkillLoad
		}
		t.emit(EventTypeToolResult, result)
	case t.now().Sub(c.progressAt) >= acpProgressEvery:
		c.progressAt = t.now()
		t.emit(EventTypeToolProgress, ToolProgressPayload{
			ToolUseID:       id,
			ToolName:        view.Name,
			ParentToolUseID: c.parent,
			ElapsedSeconds:  int(t.now().Sub(c.startedAt).Seconds()),
		})
	}
}

// carry keeps the first title and kind, the name, the latest non-empty input
// and the read location. OpenCode can retitle a shell call with its command.
func (c *acpToolCall) carry(u acp.ToolCallUpdate, claude map[string]any) {
	locations, _ := u.Locations.Value()
	for _, loc := range locations {
		if loc.Path == "" || c.location != "" && c.location != loc.Path {
			c.ambiguous = true
		}
		c.location = loc.Path
	}
	if v, ok := u.Title.Value(); ok && c.title == "" {
		c.title = v
	}
	if v, ok := u.Kind.Value(); ok && c.kind == "" {
		c.kind = v
	}
	if n, _ := claude["toolName"].(string); n != "" {
		c.name = n
	}
	if in := acpRaw(u.RawInput); hasACPInput(in) {
		c.input = in
	}
	if c.name == "Read" && claude["toolResponse"] != nil {
		c.claudeRead = c.claudeManifestRead(claude["toolResponse"])
	}
}

func (t *acpTranslator) recordToolUse(id string, c *acpToolCall, view acpToolView) {
	if c.parent == "" {
		t.flushText()
	}
	t.emitToolUse(id, c, view)
}

// flushText ends the reply's text block before a call of the run's own.
func (t *acpTranslator) flushText() {
	if t.text.wasTaken() {
		t.hadText = true
	}
	if t.text.Len() > 0 {
		t.emit(EventTypeTextBlock, TextBlockPayload{Content: t.text.String()})
		t.text.Reset()
		t.hadText = true
	}
}

func (t *acpTranslator) emitToolUse(id string, c *acpToolCall, view acpToolView) {
	c.recorded, c.progressAt = true, t.now()
	input := json.RawMessage(`{}`)
	if view.Input != nil {
		if b, err := json.Marshal(view.Input); err == nil {
			input = b
		}
	}
	t.emit(EventTypeToolUse, ToolUsePayload{ID: id, Name: view.Name, Input: input, ParentToolUseID: c.parent})
}

func (c *acpToolCall) toolName() string {
	if c.name != "" {
		return c.name
	}
	return c.title
}

// hasACPInput is false for a missing or empty rawInput, which Claude sends on
// the pending update before the real input streams in.
func hasACPInput(v any) bool {
	if m, ok := v.(map[string]any); ok {
		return len(m) > 0
	}
	return v != nil
}

// acpToolOutput is a tool's output as text, and whether a shell command exited
// non-zero. OpenCode's rawOutput wins over content blocks.
func acpToolOutput(content []acp.ToolCallContent, raw any) (string, bool) {
	if out, failed, ok := openCodeToolOutput(raw); ok {
		return out, failed
	}
	var parts []string
	for _, c := range content {
		if c.Content != nil && c.Content.Content.Text != nil {
			parts = append(parts, c.Content.Content.Text.Text)
		}
	}
	if len(parts) > 0 {
		return strings.Join(parts, "\n"), false
	}
	switch v := raw.(type) {
	case nil:
		return "", false
	case string:
		return v, false
	case []any:
		for _, e := range v {
			if m, ok := e.(map[string]any); ok {
				if s, ok := m["text"].(string); ok {
					parts = append(parts, s)
				}
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n"), false
		}
	}
	b, _ := json.Marshal(raw)
	return string(b), false
}

// openCodeToolOutput reads OpenCode's rawOutput {output, metadata: {exit}}; ok
// is false for any other shape.
func openCodeToolOutput(raw any) (out string, failed, ok bool) {
	m, _ := raw.(map[string]any)
	out, ok = m["output"].(string)
	if !ok {
		return "", false, false
	}
	meta, _ := m["metadata"].(map[string]any)
	if exit, isNum := meta["exit"].(float64); isNum && exit != 0 {
		return fmt.Sprintf("Exit code %d\n%s", int(exit), out), true, true
	}
	return out, false, true
}

// flushPartial emits the text of a cut-short turn, marked interrupted.
func (t *acpTranslator) flushPartial() {
	if t.text.Len() > 0 || t.thinking.Len() > 0 {
		t.emit(EventTypeMessageComplete, MessageCompletePayload{Text: t.text.String(), Thinking: t.thinking.String(), Interrupted: true})
	}
	t.text.Reset()
	t.thinking.Reset()
}

// pruneTools drops finished calls at the end of a turn. A turn cut short
// closes its running calls too, so a late update for one emits nothing.
func (t *acpTranslator) pruneTools(cutShort bool) {
	for id, c := range t.tools {
		switch {
		case c.done:
			delete(t.tools, id)
		case cutShort:
			c.done = true
		}
	}
}

// endTurn translates a session/prompt response.
func (t *acpTranslator) endTurn(stop acp.StopReason, rpcErr *acp.RequestError) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.flushSpawns()
	turn := acpTurnEnd{StopReason: stop, RPCErr: rpcErr, Messages: t.messages, Text: t.text.String(), HadText: t.hadText || t.text.wasTaken()}
	t.messages = nil
	t.retries = 0
	t.hadText = false
	v := t.classify(turn)
	if v.Text != nil {
		t.text.Reset()
		t.text.WriteString(*v.Text)
	}
	code := v.Code
	switch {
	case v.Complete:
		t.emit(EventTypeMessageComplete, MessageCompletePayload{Text: t.text.String(), Thinking: t.thinking.String()})
		t.text.Reset()
		t.thinking.Reset()
		t.pruneTools(false)
	case rpcErr == nil && stop == acp.StopReasonCancelled:
		t.flushPartial()
		t.pruneTools(true)
		t.emit(EventTypeTurnStopped, TurnStoppedPayload{Reason: "user"})
	case rpcErr != nil || code != "" || stop != acp.StopReasonEndTurn:
		t.flushPartial()
		t.pruneTools(true)
		if code == "" {
			code = acpDefaultErrorCode
		}
		msg := "agent stopped: " + string(stop)
		switch {
		case v.Message != "":
			msg = v.Message
		case rpcErr != nil:
			msg = fmt.Sprintf("agent error %d: %s", rpcErr.Code, rpcErr.Message)
		}
		t.emit(EventTypeRunError, RunErrorPayload{Code: code, Message: msg})
	default:
		t.emit(EventTypeMessageComplete, MessageCompletePayload{Text: t.text.String(), Thinking: t.thinking.String()})
		t.text.Reset()
		t.thinking.Reset()
		t.pruneTools(false)
	}
	t.emit(EventTypeMessageStop, nil)
}

// toolResultText returns a tool result's content as text. MCP, Agent, and
// runtime tools return an array of blocks: text blocks are joined, and other
// blocks (images) are named rather than inlined.
func toolResultText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return string(raw)
	}
	parts := make([]string, 0, len(blocks))
	for _, b := range blocks {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		} else {
			parts = append(parts, "["+b.Type+"]")
		}
	}
	return strings.Join(parts, "\n")
}

// acpPatchIfSet is a set Patch for a non-nil value and an unset one otherwise,
// so a missing field stays distinguishable from a present one.
func acpPatchIfSet[T any](v T) acp.Patch[T] {
	if any(v) == nil || reflect.ValueOf(v).IsNil() {
		return acp.Patch[T]{}
	}
	return acp.PatchSet(v)
}

// acpRaw decodes a raw JSON patch to the generic value, nil when it is unset,
// null or not valid JSON.
func acpRaw(p acp.Patch[json.RawMessage]) any {
	b, ok := p.Value()
	if !ok || len(b) == 0 {
		return nil
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return nil
	}
	return v
}

// acpMeta is the _meta map of an update with each value decoded, nil when it has none.
func acpMeta(u acp.ToolCallUpdate) map[string]any {
	m, _ := u.Meta.Value()
	return acpMetaValues(m)
}

// acpMetaValues decodes each value of a _meta map, skipping any that is not valid JSON.
func acpMetaValues(m acp.Meta) map[string]any {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, raw := range m {
		var v any
		if json.Unmarshal(raw, &v) == nil {
			out[k] = v
		}
	}
	return out
}

// acpNewMeta encodes values as a _meta map, nil when there are none or one does not encode.
func acpNewMeta(values map[string]any) acp.Meta {
	m, err := acp.NewMeta(values)
	if err != nil {
		return nil
	}
	return m
}

// acpContent is the content blocks of an update, nil when it has none.
func acpContent(u acp.ToolCallUpdate) []acp.ToolCallContent {
	c, _ := u.Content.Value()
	return c
}
