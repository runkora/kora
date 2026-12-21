package sessionmanager

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	acp "github.com/coder/acp-go-sdk"

	"github.com/runkora/kora/backend/internal/agents/sandbox/runfs"
)

// Load the same ACP updates the adapters send, including the fields stripped
// from the recorded tool input.
func TestACPSkillLoads(t *testing.T) {
	work := t.TempDir()
	dir := filepath.Join(runfs.SkillsDir(work), ".agents/skills/review")
	manifest := dir + "/SKILL.md"
	claude := `{"sessionUpdate":"tool_call","toolCallId":"c","title":"Preparing","_meta":{"claudeCode":{"toolName":"Skill"}},"rawInput":{}}`
	input := `{"sessionUpdate":"tool_call_update","toolCallId":"c","rawInput":{"skill":"review"}}`
	oc := `{"sessionUpdate":"tool_call","toolCallId":"c","title":"skill","status":"pending","rawInput":{}}`
	ocIn := `{"sessionUpdate":"tool_call_update","toolCallId":"c","title":"skill","status":"in_progress","rawInput":{"name":"review"}}`
	ocOut := `{"sessionUpdate":"tool_call_update","toolCallId":"c","status":"completed","title":"Loaded skill: review","rawOutput":{"output":"instructions","metadata":{"name":"review","dir":"` + dir + `"}}}`
	read := `{"sessionUpdate":"tool_call","toolCallId":"c","title":"Read file","kind":"read","status":"in_progress","locations":[{"path":"` + manifest + `"}]}`
	done := `{"sessionUpdate":"tool_call_update","toolCallId":"c","status":"completed"}`
	success := `{"sessionUpdate":"tool_call_update","toolCallId":"c","status":"completed","rawOutput":{"exit_code":0},"_meta":{"terminal_output_delta":{"data":"instructions\n"}}}`
	cxStart := `{"sessionUpdate":"tool_call","toolCallId":"c","kind":"execute","status":"in_progress","rawInput":{"command":"cat $P"}}`
	cxInputResult := strings.Replace(cxStart, `"command":`, `"aggregatedOutput":"instructions\n","exitCode":0,"command":`, 1)
	cxChunk := `{"sessionUpdate":"tool_call_update","toolCallId":"c","_meta":{"terminal_output_delta":{"data":"instr"}}}`
	cxEnd := `{"sessionUpdate":"tool_call_update","toolCallId":"c","status":"completed","_meta":{"terminal_exit":{"exit_code":0},"terminal_output_delta":{"data":"uctions\n"}}}`
	ccStart := `{"sessionUpdate":"tool_call","toolCallId":"c","kind":"read","_meta":{"claudeCode":{"toolName":"Read"}},"locations":[{"path":"` + manifest + `"}]}`
	ccFile := `{"sessionUpdate":"tool_call_update","toolCallId":"c","_meta":{"claudeCode":{"toolName":"Read","toolResponse":{"type":"text","file":{"filePath":"` + manifest + `","content":"instructions\n","startLine":1,"numLines":2,"totalLines":2}}}}}`
	ccBash := `{"sessionUpdate":"tool_call","toolCallId":"c","kind":"execute","_meta":{"claudeCode":{"toolName":"Bash"}}}`
	ccEnd := `{"sessionUpdate":"tool_call_update","toolCallId":"c","status":"completed","rawOutput":"instructions"}`
	shellDir := `{"sessionUpdate":"tool_call_update","toolCallId":"c","locations":[{"path":"/work"}],"rawInput":{"command":"cat $P","cwd":"/work"}}`
	otherDir := strings.Replace(shellDir, `"path":"/work"`, `"path":"/other"`, 1)
	ocRead := `{"sessionUpdate":"tool_call","toolCallId":"c","title":"read","kind":"read","locations":[{"path":"` + manifest + `"}]}`
	ocFile := `{"sessionUpdate":"tool_call_update","toolCallId":"c","status":"completed","rawOutput":{"output":"<content>1: instructions</content>","metadata":{"truncated":false,"display":{"type":"file","path":"` + manifest + `","text":"instructions","lineStart":1,"lineEnd":1,"totalLines":1,"truncated":false}}}}`
	ocBash := `{"sessionUpdate":"tool_call","toolCallId":"c","title":"bash","kind":"execute","locations":[{"path":"/work"}],"rawInput":{"cwd":"/work"}}`
	ocEnd := `{"sessionUpdate":"tool_call_update","toolCallId":"c","status":"completed","title":"cat $P","rawOutput":{"output":"instructions\n","metadata":{"exit":0,"truncated":false}}}`
	failed := `{"sessionUpdate":"tool_call_update","toolCallId":"c","status":"failed"}`
	cx, op, cc := &codexProfile{}, &openCodeProfile{}, &claudeProfile{}
	for _, tt := range []struct {
		name    string
		profile acpProfile
		wire    []string
		want    string
	}{
		{"claude streamed input", cc, []string{claude, input, done, done}, `{"name":"review","harness":"claude-code","kind":"native"}`},
		{"claude failed", cc, []string{claude, input, failed}, ""},
		{"claude different skill", cc, []string{claude, strings.Replace(input, "review", "other", 1), done}, ""},
		{"title alone", cc, []string{`{"sessionUpdate":"tool_call","toolCallId":"c","title":"Skill"}`, input, done}, ""},
		{"opencode", op, []string{oc, ocIn, ocOut}, `{"name":"review","harness":"opencode","kind":"native"}`},
		{"opencode checkout", op, []string{oc, ocIn, strings.Replace(ocOut, dir, work+"/.agents/skills/review", 1)}, ""},
		{"opencode different name", op, []string{oc, strings.Replace(ocIn, "review", "other", 1), ocOut}, ""},
		{"opencode no metadata", op, []string{oc, ocIn, done}, ""},
		{"codex", cx, []string{read, success}, `{"name":"review","harness":"codex","kind":"manifest_read"}`},
		{"codex real path", cx, []string{strings.Replace(read, ".agents", ".claude", 1), success}, `{"name":"review","harness":"codex","kind":"manifest_read"}`},
		{"claude read", cc, []string{ccStart, ccFile, done, done}, `{"name":"review","harness":"claude-code","kind":"manifest_read"}`},
		{"claude read missing final newline", cc, []string{ccStart, strings.Replace(ccFile, `\n`, "", 1), done}, ""},
		{"claude read failed", cc, []string{ccStart, ccFile, failed}, ""},
		{"claude partial", cc, []string{ccStart, strings.Replace(ccFile, `"numLines":2`, `"numLines":1`, 1), done}, ""},
		{"claude other file", cc, []string{ccStart, strings.Replace(ccFile, manifest, "/other", 1), done}, ""},
		{"claude bash omits final newline", cc, []string{ccBash, ccEnd}, `{"name":"review","harness":"claude-code","kind":"manifest_content"}`},
		{"claude shell cwd", cc, []string{ccBash, shellDir, ccEnd}, `{"name":"review","harness":"claude-code","kind":"manifest_content"}`},
		{"claude shell mismatched cwd", cc, []string{ccBash, otherDir, ccEnd}, ""},
		{"claude shell ambiguous location", cc, []string{ccBash, otherDir, shellDir, ccEnd}, ""},
		{"claude other tool", cc, []string{strings.Replace(ccBash, "Bash", "Agent", 1), ccEnd}, ""},
		{"claude extra output", cc, []string{ccBash, strings.Replace(ccEnd, "instructions", "instructions end", 1)}, ""},
		{"opencode read omits final newline", op, []string{ocRead, ocFile}, `{"name":"review","harness":"opencode","kind":"manifest_read"}`},
		{"opencode truncated", op, []string{ocRead, strings.Replace(ocFile, `"truncated":false`, `"truncated":true`, 1)}, ""},
		{"opencode partial", op, []string{ocRead, strings.Replace(ocFile, `"totalLines":1`, `"totalLines":2`, 1)}, ""},
		{"opencode bash", op, []string{ocBash, ocEnd}, `{"name":"review","harness":"opencode","kind":"manifest_content"}`},
		{"opencode bash missing final newline", op, []string{ocBash, strings.Replace(ocEnd, `\n`, "", 1)}, ""},
		{"opencode missing exit", op, []string{ocBash, strings.Replace(ocEnd, `"exit":0,`, "", 1)}, ""},
		{"opencode nonzero exit", op, []string{ocBash, strings.Replace(ocEnd, `"exit":0`, `"exit":1`, 1)}, ""},
		{"opencode mismatched location", op, []string{strings.Replace(ocBash, "/work", "/other", 1), ocEnd}, ""},
		{"codex streamed shell", cx, []string{cxStart, cxChunk, cxEnd, cxEnd}, `{"name":"review","harness":"codex","kind":"manifest_content"}`},
		{"codex shell cwd", cx, []string{cxStart, shellDir, success}, `{"name":"review","harness":"codex","kind":"manifest_content"}`},
		{"codex shell mismatched cwd", cx, []string{cxStart, otherDir, success}, ""},
		{"codex shell ambiguous location", cx, []string{cxStart, otherDir, shellDir, success}, ""},
		{"codex partial", cx, []string{read, strings.Replace(success, "instructions", "first", 1)}, ""},
		{"codex wrong content", cx, []string{read, strings.Replace(success, "instructions", "instructioNs", 1)}, ""},
		{"codex no final newline", cx, []string{read, strings.Replace(success, `\n`, "", 1)}, ""},
		{"codex shell missing final newline", cx, []string{cxStart, cxChunk, strings.Replace(cxEnd, `\n`, "", 1)}, ""},
		{"codex shell failed", cx, []string{cxStart, cxChunk, strings.Replace(cxEnd, `"exit_code":0`, `"exit_code":1`, 1)}, ""},
		{"codex missing exit", cx, []string{read, strings.Replace(success, `"rawOutput":{"exit_code":0},`, "", 1)}, ""},
		{"codex result in input", cx, []string{cxInputResult, done}, ""},
		{"codex input cannot override output", cx, []string{cxInputResult, strings.Replace(success, "instructions", "wrong", 1)}, ""},
		{"codex failed", cx, []string{read, failed}, ""},
		{"codex nonzero exit", cx, []string{read, strings.Replace(success, ":0", ":1", 1)}, ""},
		{"codex checkout", cx, []string{strings.Replace(read, dir, work+"/.agents/skills/review", 1), success}, ""},
		{"codex different location", cx, []string{read, `{"sessionUpdate":"tool_call_update","toolCallId":"c","locations":[{"path":"/unrelated"}]}`, success}, ""},
		{"codex traversal", cx, []string{strings.Replace(read, "/SKILL.md", "/sub/../SKILL.md", 1), success}, ""},
		{"codex execute", cx, []string{strings.Replace(read, `"read"`, `"execute"`, 1), success}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var events []Event
			tr := newACPTranslator(func(typ EventType, value any) {
				ev, err := newEvent(typ, value)
				if err != nil {
					t.Fatal(err)
				}
				events = append(events, ev)
			}, nil)
			tr.view = tt.profile.ToolView
			tr.skills = indexACPSkills(work, []SessionSkill{skill(&fakeBlobs{}, "review", map[string]string{"SKILL.md": "instructions\n"})})
			for _, b := range tt.wire {
				var u acp.SessionUpdate
				if err := json.Unmarshal([]byte(b), &u); err != nil {
					t.Fatal(err)
				}
				tr.handleSessionUpdate(u, "session")
			}
			wantTypes(t, events, EventTypeToolUse, EventTypeToolResult)
			got := payloadOf[map[string]json.RawMessage](t, events[1])
			if string(got["skill_load"]) != tt.want || string(got["tool_use_id"]) != `"c"` {
				t.Fatalf("result %s, want load %s", events[1].Payload, tt.want)
			}
		})
	}
}

func TestACPSkillLoadsPerSession(t *testing.T) {
	var results []ToolResultPayload
	tr := newACPTranslator(func(typ EventType, value any) {
		if typ == EventTypeToolResult {
			results = append(results, value.(ToolResultPayload))
		}
	}, nil)
	tr.setRoot("root")
	tr.subagent("child", func(string, string) (acpToolView, string) { return acpToolView{Name: "worker"}, "started" })
	results = nil
	tr.view = (&claudeProfile{}).ToolView
	tr.skills = indexACPSkills(t.TempDir(), []SessionSkill{skill(&fakeBlobs{}, "review", map[string]string{"SKILL.md": "instructions"})})
	start := acp.SessionUpdate{ToolCall: &acp.SessionUpdateToolCall{ToolCallId: "same", Status: acp.ToolCallStatusPending, Meta: acp.Meta{"claudeCode": json.RawMessage(`{"toolName":"Skill"}`)}, RawInput: json.RawMessage(`{"skill":"review"}`)}}
	end := acp.SessionUpdate{ToolCallUpdate: &acp.SessionToolCallUpdate{ToolCallId: "same", Status: acp.PatchSet(acp.ToolCallStatusCompleted)}}
	tr.setReplaying(true)
	tr.handleSessionUpdate(start, "root")
	tr.handleSessionUpdate(end, "root")
	tr.setReplaying(false)
	tr.handleSessionUpdate(start, "root")
	tr.handleSessionUpdate(start, "child")
	tr.handleSessionUpdate(end, "child")
	tr.handleSessionUpdate(end, "root")
	if len(results) != 2 || results[0].ParentToolUseID != "child" || results[1].ParentToolUseID != "" || results[0].SkillLoad == nil || results[1].SkillLoad == nil {
		t.Fatalf("results = %+v", results)
	}
}

func TestClaudeSkillNameCollision(t *testing.T) {
	work := t.TempDir()
	skills := []SessionSkill{skill(&fakeBlobs{}, "review", map[string]string{"SKILL.md": "instructions"}), skill(&fakeBlobs{}, "skipped", map[string]string{"README.md": "instructions"})}
	index := indexACPSkills(work, skills)
	if !index.uniqueClaudeSkill("review") || index.uniqueClaudeSkill("skipped") {
		t.Fatal("expected only the written skill")
	}
	if err := os.MkdirAll(filepath.Join(work, skillsClaudeDir, "review"), 0700); err != nil {
		t.Fatal(err)
	}
	if index.uniqueClaudeSkill("review") {
		t.Fatal("attributed a skill shadowed by the checkout")
	}
}

func TestACPCallKeyMissingParent(t *testing.T) {
	tr := newACPTranslator(nil, nil)
	one := acpCallKey{parent: "one", id: "same"}
	tr.tools[one] = &acpToolCall{}
	if got := tr.callKey("", "same", false, nil); got != one {
		t.Fatalf("lost parent: %+v", got)
	}
	tr.tools[acpCallKey{parent: "two", id: "same"}] = &acpToolCall{}
	if got := tr.callKey("", "same", false, nil); got != (acpCallKey{id: "same"}) {
		t.Fatalf("guessed parent: %+v", got)
	}
}

func TestACPManifestIdentity(t *testing.T) {
	blobs := &fakeBlobs{}
	review := skill(blobs, "review", map[string]string{"SKILL.md": "instructions\n"})
	stale := review
	stale.Commit = ""
	for _, tt := range []struct {
		name   string
		skills []SessionSkill
	}{
		{"no revision", []SessionSkill{stale}},
		{"duplicate name", []SessionSkill{review, review}},
		{"same contents", []SessionSkill{review, skill(blobs, "other", map[string]string{"SKILL.md": "instructions\n"})}},
		{"omitted newline collision", []SessionSkill{review, skill(blobs, "other", map[string]string{"SKILL.md": "instructions"})}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			idx := indexACPSkills(t.TempDir(), tt.skills)
			if got := idx.matchManifest("instructions", true); got != "" {
				t.Fatalf("unexpected match %q", got)
			}
		})
	}
}
