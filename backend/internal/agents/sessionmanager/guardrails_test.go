package sessionmanager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	smclient "github.com/runkora/kora/backend/internal/platform/clients/sessionmanager"
	"github.com/runkora/kora/backend/internal/platform/events"
)

func TestIsSleepCommand(t *testing.T) {
	tests := []struct {
		command string
		want    bool
	}{
		{"sleep 5", true},
		{"sleep 1; echo waiting_placeholder3", true},
		{"sleep 20 && echo done", true},
		{"true", true},
		{":", true},
		{"sleep 1\nsleep 2", true},
		{"sleep 3; test -f ready.flag && echo READY || echo waiting", true},
		{"sleep 5; cat /tmp/x.log", true},
		{"test -f ready.flag", false},
		{"echo hello-check", false},
		{"go vet ./...", false},
		{"sleep 5 && go test ./...", false},
		{"true || rm -rf build", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.command, func(t *testing.T) {
			if got := isSleepCommand(tt.command); got != tt.want {
				t.Errorf("isSleepCommand(%q) = %v, want %v", tt.command, got, tt.want)
			}
		})
	}
}

func TestGuardrails_WithDefaults(t *testing.T) {
	got := Guardrails{RepeatedCallWarn: 3, RepeatedCallPause: 2, WaitRearmPause: -1}.withDefaults()
	d := DefaultGuardrails()
	if got.RepeatedCallWarn != 3 || got.RepeatedCallPause != 6 {
		t.Errorf("repeated call thresholds = %d/%d, want 3/6 (pause kept above warn)", got.RepeatedCallWarn, got.RepeatedCallPause)
	}
	if got.WaitRearmWarn != d.WaitRearmWarn || got.WaitRearmPause != d.WaitRearmPause {
		t.Errorf("wait thresholds = %d/%d, want defaults", got.WaitRearmWarn, got.WaitRearmPause)
	}
	if got.SandboxProvisionAttempts != d.SandboxProvisionAttempts || got.SandboxProvisionBudget != d.SandboxProvisionBudget {
		t.Errorf("sandbox settings not defaulted: %+v", got)
	}
}

func toolUse(t *testing.T, id, name string, input any) Event {
	t.Helper()
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	ev, err := newEvent(EventTypeToolUse, ToolUsePayload{ID: id, Name: name, Input: raw})
	if err != nil {
		t.Fatal(err)
	}
	return ev
}

func toolResult(t *testing.T, id string, isError bool) Event {
	t.Helper()
	ev, err := newEvent(EventTypeToolResult, ToolResultPayload{ToolUseID: id, Content: "out", IsError: isError})
	if err != nil {
		t.Fatal(err)
	}
	return ev
}

var testLimits = Guardrails{RepeatedCallWarn: 3, RepeatedCallPause: 5, WaitRearmWarn: 2, WaitRearmPause: 4}.withDefaults()

// verdicts feeds events through a guard and returns the non-OK verdicts by
// event index.
func verdicts(g *loopGuard, events []Event) map[int]loopVerdict {
	out := map[int]loopVerdict{}
	for i, ev := range events {
		if v, _ := g.observe(ev, testLimits, "Acme"); v != loopOK {
			out[i] = v
		}
	}
	return out
}

func TestLoopGuard_RepeatedCalls(t *testing.T) {
	var events []Event
	for i := range 5 {
		id := fmt.Sprintf("t%d", i)
		events = append(events, toolUse(t, id, "Read", map[string]string{"file_path": "/x"}), toolResult(t, id, true))
	}
	got := verdicts(&loopGuard{}, events)
	want := map[int]loopVerdict{4: loopWarn, 8: loopPause}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("verdicts = %v, want %v", got, want)
	}
}

// Claude Code relabels each Bash call; the label must not hide a repeat.
func TestLoopGuard_DescriptionDoesNotHideARepeat(t *testing.T) {
	g := &loopGuard{}
	var got []loopVerdict
	for i := range 5 {
		in := map[string]string{"command": "cat missing-file.txt", "description": fmt.Sprintf("attempt %d of 5", i+1)}
		if v, _ := g.observe(toolUse(t, fmt.Sprintf("t%d", i), "Bash", in), testLimits, "Acme"); v != loopOK {
			got = append(got, v)
		}
	}
	if fmt.Sprint(got) != fmt.Sprint([]loopVerdict{loopWarn, loopPause}) {
		t.Errorf("verdicts = %v, want warn then pause", got)
	}
}

func TestLoopGuard_DifferentCallBreaksTheStreak(t *testing.T) {
	g := &loopGuard{}
	same := map[string]string{"command": "gh pr view 1"}
	events := []Event{
		toolUse(t, "a", "Bash", same),
		toolUse(t, "b", "Bash", same),
		toolUse(t, "c", "Bash", map[string]string{"command": "gh pr view 2"}),
		toolUse(t, "d", "Bash", same),
		toolUse(t, "e", "Bash", same),
	}
	if got := verdicts(g, events); len(got) != 0 {
		t.Errorf("expected no verdicts once the streak is broken, got %v", got)
	}
}

// The b6c91509 loop: read the monitor output, fail to provision, re-arm the
// monitor. Different calls each time, no progress.
func TestLoopGuard_WaitRearmsWithoutProgress(t *testing.T) {
	var events []Event
	for i := range 4 {
		r, p, m := fmt.Sprintf("r%d", i), fmt.Sprintf("p%d", i), fmt.Sprintf("m%d", i)
		events = append(events,
			toolUse(t, r, "Read", map[string]string{"file_path": fmt.Sprintf("/tasks/%d.output", i)}), toolResult(t, r, false),
			toolUse(t, p, "mcp__runtime__provision_sandbox", map[string]int{"n": i}), toolResult(t, p, true),
			toolUse(t, m, "Monitor", map[string]string{"command": fmt.Sprintf("probe %d", i)}), toolResult(t, m, false),
		)
	}
	got := verdicts(&loopGuard{}, events)
	want := map[int]loopVerdict{10: loopWarn, 22: loopPause}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("verdicts = %v, want %v", got, want)
	}
}

func TestLoopGuard_ProgressResetsWaits(t *testing.T) {
	g := &loopGuard{}
	events := []Event{
		toolUse(t, "s1", "Bash", map[string]string{"command": "sleep 5"}),
		toolUse(t, "b1", "Bash", map[string]string{"command": "go test ./..."}),
		toolResult(t, "b1", false),
		toolUse(t, "s2", "Bash", map[string]string{"command": "sleep 6"}),
		toolUse(t, "b2", "Bash", map[string]string{"command": "git push"}),
		toolResult(t, "b2", false),
		toolUse(t, "s3", "Bash", map[string]string{"command": "sleep 7"}),
	}
	if got := verdicts(g, events); len(got) != 0 {
		t.Errorf("waits separated by progress must not trip the guard, got %v", got)
	}
}

func TestLoopGuard_ResetClearsCounts(t *testing.T) {
	g := &loopGuard{}
	in := map[string]string{"command": "sleep 1"}
	g.observe(toolUse(t, "a", "Bash", in), testLimits, "Acme")
	g.reset()
	if v, _ := g.observe(toolUse(t, "b", "Bash", in), testLimits, "Acme"); v != loopOK {
		t.Errorf("verdict after reset = %v, want OK", v)
	}
}

// failingNotifier fails the first failures provision calls and records run
// errors and guardrail warnings.
type failingNotifier struct {
	NoopNotifier
	mu        sync.Mutex
	failures  int
	failWith  error // the error each failing attempt returns; nil returns a plain 500
	calls     int
	runErrors []RunErrorPayload
	warnings  []GuardrailWarningPayload
	stops     []string
	statuses  []SandboxStatusPayload
}

func (n *failingNotifier) ProvisionSandbox(_ context.Context, _ string, _ string, _ bool) (Sandbox, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.calls++
	if n.calls <= n.failures {
		if n.failWith != nil {
			return Sandbox{}, n.failWith
		}
		return Sandbox{}, errors.New("provision-sandbox returned 500")
	}
	// An address nothing listens on, so the egress canary fails at once.
	return Sandbox{Endpoint: "127.0.0.1:1", ExecToken: "tok"}, nil
}

func (n *failingNotifier) Notify(_ context.Context, _ string, ev Event) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	switch ev.Type {
	case EventTypeRunError:
		var p RunErrorPayload
		_ = json.Unmarshal(ev.Payload, &p)
		n.runErrors = append(n.runErrors, p)
	case EventTypeGuardrailWarning:
		var p GuardrailWarningPayload
		_ = json.Unmarshal(ev.Payload, &p)
		n.warnings = append(n.warnings, p)
	case EventTypeSandboxStatus:
		var p SandboxStatusPayload
		_ = json.Unmarshal(ev.Payload, &p)
		n.statuses = append(n.statuses, p)
	case EventTypeTurnStopped:
		var p TurnStoppedPayload
		_ = json.Unmarshal(ev.Payload, &p)
		n.stops = append(n.stops, p.Reason)
	}
	return nil
}

func fastGuardrails() Guardrails {
	return Guardrails{SandboxProvisionAttempts: 3, SandboxProvisionBackoff: time.Millisecond, SandboxProvisionBudget: time.Second}
}

func TestProvisionSandbox_RetriesThenSucceeds(t *testing.T) {
	n := &failingNotifier{failures: 2}
	reg, _ := newTestRegistry(t, n)
	setGuardrails(reg, fastGuardrails())
	hostSession(reg, "run-1")

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := reg.ProvisionSandbox(ctx, "run-1", "", false); err != nil {
		t.Fatalf("ProvisionSandbox: %v", err)
	}
	if n.calls != 3 {
		t.Errorf("calls = %d, want 3", n.calls)
	}
	if len(n.runErrors) != 0 {
		t.Errorf("a recovered sandbox must not record a run error, got %v", n.runErrors)
	}
}

func TestProvisionSandbox_LostAfterAttemptsFailsFastUntilUserReplies(t *testing.T) {
	n := &failingNotifier{failures: 100}
	reg, ws := newTestRegistry(t, n)
	setGuardrails(reg, fastGuardrails())
	hostSession(reg, "run-1")
	reg.sessions["run-1"].runner = newStubRunner(nil)
	if err := os.MkdirAll(filepath.Join(ws, "run-1"), 0o700); err != nil {
		t.Fatal(err)
	}

	_, err := reg.ProvisionSandbox(context.Background(), "run-1", "", false)
	if !errors.Is(err, ErrSandboxLost) {
		t.Fatalf("err = %v, want ErrSandboxLost", err)
	}
	if n.calls != 3 {
		t.Errorf("calls = %d, want the 3 attempts", n.calls)
	}
	if len(n.runErrors) != 1 || n.runErrors[0].Code != events.RunErrorSandboxLost {
		t.Fatalf("run errors = %v, want one sandbox_lost", n.runErrors)
	}
	if !strings.Contains(n.runErrors[0].Message, "Files under "+filepath.Join(ws, "run-1")+" are intact") {
		t.Errorf("message must say the workspace survived: %q", n.runErrors[0].Message)
	}

	// Further requests fail without calling kora-agents or recording again.
	if _, err := reg.ProvisionSandbox(context.Background(), "run-1", "", false); !errors.Is(err, ErrSandboxLost) {
		t.Fatalf("second err = %v, want ErrSandboxLost", err)
	}
	if n.calls != 3 || len(n.runErrors) != 1 {
		t.Errorf("after loss: calls = %d, run errors = %d; want 3 and 1", n.calls, len(n.runErrors))
	}

	// A user message lifts the block.
	if err := reg.Send(context.Background(), "run-1", "", "try again"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if _, err := reg.ProvisionSandbox(context.Background(), "run-1", "", false); !errors.Is(err, ErrSandboxLost) {
		t.Fatalf("third err = %v", err)
	}
	if n.calls != 6 {
		t.Errorf("calls after the user replied = %d, want 6", n.calls)
	}
}

// guardRunner records what the loop guard sends and whether it interrupted.
type guardRunner struct {
	*stubRunner
	mu          sync.Mutex
	sent        []string
	interrupted bool
}

func (r *guardRunner) Send(_ context.Context, text string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = append(r.sent, text)
	return nil
}

func (r *guardRunner) Interrupt() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.interrupted = true
	return nil
}

func TestDrain_LoopGuardWarnsThenPauses(t *testing.T) {
	n := &failingNotifier{}
	reg, _ := newTestRegistry(t, n)
	setGuardrails(reg, Guardrails{RepeatedCallWarn: 2, RepeatedCallPause: 3})
	runner := &guardRunner{stubRunner: newStubRunner(nil)}
	if err := reg.Create(context.Background(), SessionConfig{RunID: "run-1", Runner: runner}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	in := map[string]string{"command": "gh pr view 7"}
	runner.events <- toolUse(t, "a", "Bash", in)
	runner.events <- toolUse(t, "b", "Bash", in)
	runner.events <- toolUse(t, "c", "Bash", in)
	// An unbuffered send returns once drain has taken the event, so this one
	// guarantees the previous one was fully handled.
	// The runner reports the stop the pause caused, then a later user stop.
	stopped, _ := newEvent(EventTypeTurnStopped, TurnStoppedPayload{Reason: "user"})
	runner.events <- stopped
	runner.events <- stopped
	runner.events <- toolUse(t, "d", "Read", map[string]string{"file_path": "/x"})
	// Close before reading the notifier: drain may still be inside Notify.
	_ = reg.Close(context.Background(), "run-1")

	runner.mu.Lock()
	sent, interrupted := runner.sent, runner.interrupted
	runner.mu.Unlock()
	if len(sent) != 1 || !strings.Contains(sent[0], "Acme guardrail") {
		t.Errorf("warnings sent = %q, want one", sent)
	}
	if !interrupted {
		t.Error("expected the run to be interrupted at the pause threshold")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.runErrors) != 1 || n.runErrors[0].Code != events.RunErrorLoopDetected {
		t.Errorf("run errors = %v, want one loop_detected", n.runErrors)
	}
	want := GuardrailWarningPayload{Kind: events.GuardrailRepeatedCall, Count: 2, Tool: "Bash"}
	if len(n.warnings) != 1 || n.warnings[0] != want {
		t.Errorf("recorded warnings = %v, want [%v]", n.warnings, want)
	}
	if fmt.Sprint(n.stops) != "[guardrail user]" {
		t.Errorf("recorded stop reasons = %v, want [guardrail user]", n.stops)
	}
}

// Polling that sees its result change is progress, not a loop.
func TestLoopGuard_RepeatedCallWithChangingResultIsNotALoop(t *testing.T) {
	g := &loopGuard{}
	in := map[string]string{"task_id": "b1"}
	for i := range 10 {
		id := fmt.Sprintf("t%d", i)
		if v, _ := g.observe(toolUse(t, id, "TaskOutput", in), testLimits, "Acme"); v != loopOK {
			t.Fatalf("call %d: verdict %v, want OK", i, v)
		}
		ev, _ := newEvent(EventTypeToolResult, ToolResultPayload{ToolUseID: id, Content: fmt.Sprintf("line %d", i)})
		g.observe(ev, testLimits, "Acme")
	}
}

// Filler between re-arms that only looks (echo, tail, notes) is not progress.
func TestLoopGuard_LookOnlyFillerDoesNotResetWaits(t *testing.T) {
	g := &loopGuard{}
	var got []loopVerdict
	for i := range 4 {
		f, m := fmt.Sprintf("f%d", i), fmt.Sprintf("m%d", i)
		for _, ev := range []Event{
			toolUse(t, f, "Bash", map[string]string{"command": fmt.Sprintf("echo still waiting; tail -5 /tmp/x%d.log", i)}), toolResult(t, f, false),
			toolUse(t, m, "Monitor", map[string]int{"n": i}), toolResult(t, m, false),
		} {
			if v, _ := g.observe(ev, testLimits, "Acme"); v != loopOK {
				got = append(got, v)
			}
		}
	}
	if fmt.Sprint(got) != fmt.Sprint([]loopVerdict{loopWarn, loopPause}) {
		t.Errorf("verdicts = %v, want warn then pause", got)
	}
}

func TestIsLookOnlyCommand(t *testing.T) {
	for cmd, want := range map[string]bool{
		"echo still waiting":      true,
		"sleep 5; cat /tmp/x.log": true,
		"date":                    true,
		"git push":                false,
		"grep -l TODO -r . | xargs sed -i s/a/b/": false,
		"": false,
	} {
		if got := isLookOnlyCommand(cmd); got != want {
			t.Errorf("isLookOnlyCommand(%q) = %v, want %v", cmd, got, want)
		}
	}
}

// The warning goes to the model through Send, and is recorded.
func TestApplyLoopGuard_WarningIsSentAndRecorded(t *testing.T) {
	n := &failingNotifier{}
	reg, _ := newTestRegistry(t, n)
	setGuardrails(reg, Guardrails{RepeatedCallWarn: 2, RepeatedCallPause: 3})
	runner := &sendRecorder{stubRunner: newStubRunner(nil)}
	s := &session{runID: "run-1", runner: runner, done: make(chan struct{})}
	in := map[string]string{"command": "gh pr view 7"}
	reg.applyLoopGuard(context.Background(), s, toolUse(t, "a", "Bash", in))
	reg.applyLoopGuard(context.Background(), s, toolUse(t, "b", "Bash", in))
	if len(runner.sent) != 1 || !strings.Contains(runner.sent[0], "Acme guardrail") {
		t.Errorf("sent %q, want one warning", runner.sent)
	}
	if len(n.warnings) != 1 {
		t.Errorf("recorded warnings = %v, want one", n.warnings)
	}
}

type sendRecorder struct {
	*stubRunner
	sent []string
}

func (r *sendRecorder) Send(_ context.Context, text string) error {
	r.sent = append(r.sent, text)
	return nil
}

// Retries stop when the session closes, so a closed run cannot get a sandbox pod.
func TestProvisionSandbox_RetriesStopWhenSessionCloses(t *testing.T) {
	n := &failingNotifier{failures: 100}
	reg, _ := newTestRegistry(t, n)
	setGuardrails(reg, Guardrails{SandboxProvisionAttempts: 3, SandboxProvisionBackoff: time.Hour, SandboxProvisionBudget: time.Hour})
	runCtx, cancel := context.WithCancel(context.Background())
	hostSession(reg, "run-1")
	reg.sessions["run-1"].runCtx = runCtx

	done := make(chan error)
	go func() {
		_, err := reg.ProvisionSandbox(context.Background(), "run-1", "", false)
		done <- err
	}()
	for {
		n.mu.Lock()
		calls := n.calls
		n.mu.Unlock()
		if calls == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.calls != 1 || len(n.runErrors) != 0 {
		t.Errorf("after close: calls = %d, run errors = %v; want 1 and none", n.calls, n.runErrors)
	}
}

// The fast-fail answer is a 503 that carries the model-facing message.
func TestHandleProvisionSandbox_LostSandboxIs503(t *testing.T) {
	c, ws := sandboxTestController(t)
	hostSession(c.registry, "run-1")
	s := c.registry.sessions["run-1"]
	s.sandboxLost.Store(true)
	s.lostAttempts.Store(3)
	tok, err := mintRunToken(ws, "run-1")
	if err != nil {
		t.Fatal(err)
	}

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/internal/session/run-1/provision-sandbox", strings.NewReader("{}"))
	r.SetPathValue("runID", "run-1")
	r.Header.Set(runTokenHeader, tok)
	c.handleProvisionSandbox(w, r)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
	var body struct{ Code, Message string }
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body.Code != events.RunErrorSandboxLost || !strings.Contains(body.Message, "after 3 attempt(s)") {
		t.Errorf("body = %+v", body)
	}
}

// A user reply that lands while retries are in flight wins: the late failure
// neither re-blocks the run nor records a loss.
func TestMarkSandboxLost_StaleEpochIsIgnored(t *testing.T) {
	n := &failingNotifier{}
	reg, _ := newTestRegistry(t, n)
	hostSession(reg, "run-1")
	s := reg.sessions["run-1"]
	epoch := s.sandboxEpoch.Load()
	reg.userReplied(s)
	if reg.markSandboxLost(context.Background(), s, 3, "", epoch) {
		t.Fatal("markSandboxLost claimed a loss from before the user replied")
	}
	if s.sandboxLost.Load() || len(n.runErrors) != 0 {
		t.Errorf("lost = %v, run errors = %v; want neither", s.sandboxLost.Load(), n.runErrors)
	}
}

// An agent process that exits on its own stops its session's sandbox retries.
func TestProvisionSandbox_RetriesStopWhenRunnerExits(t *testing.T) {
	n := &failingNotifier{failures: 100}
	reg, _ := newTestRegistry(t, n)
	setGuardrails(reg, Guardrails{SandboxProvisionAttempts: 3, SandboxProvisionBackoff: time.Hour, SandboxProvisionBudget: time.Hour})
	runner := newStubRunner(nil)
	if err := reg.Create(context.Background(), SessionConfig{RunID: "run-1", Runner: runner}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	done := make(chan error)
	go func() {
		_, err := reg.ProvisionSandbox(context.Background(), "run-1", "", false)
		done <- err
	}()
	for {
		n.mu.Lock()
		calls := n.calls
		n.mu.Unlock()
		if calls == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	_ = runner.Close()
	err := <-done
	if errors.Is(err, ErrSandboxLost) {
		t.Errorf("err = %v; a canceled retry must not report the sandbox lost", err)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, e := range n.runErrors {
		if e.Code == events.RunErrorSandboxLost {
			t.Errorf("recorded %v after the runner exited", e)
		}
	}
}

// A run's own thresholds apply to that run; anything it leaves unset falls back
// to the registry's.
func TestDrain_RunGuardrailsOverrideTheRegistry(t *testing.T) {
	n := &failingNotifier{}
	reg, _ := newTestRegistry(t, n)
	runner := &guardRunner{stubRunner: newStubRunner(nil)}
	custom := RunGuardrails{RepeatedCallWarn: 2, RepeatedCallPause: 3}.guardrails()
	if err := reg.Create(context.Background(), SessionConfig{RunID: "run-1", Runner: runner, Guardrails: custom}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	in := map[string]string{"command": "gh pr view 7"}
	for _, id := range []string{"a", "b", "c"} {
		runner.events <- toolUse(t, id, "Bash", in)
	}
	runner.events <- toolUse(t, "d", "Read", map[string]string{"file_path": "/x"})
	_ = reg.Close(context.Background(), "run-1")

	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.warnings) != 1 || n.warnings[0].Count != 2 || len(n.runErrors) != 1 || n.runErrors[0].Code != events.RunErrorLoopDetected {
		t.Errorf("warnings %v, run errors %v; want a warning at 2 and a pause at 3", n.warnings, n.runErrors)
	}
	s := &session{guardrails: custom}
	if got := reg.limits(s); got.WaitRearmWarn != DefaultGuardrails().WaitRearmWarn || got.SandboxProvisionAttempts != DefaultGuardrails().SandboxProvisionAttempts {
		t.Errorf("unset thresholds did not fall back: %+v", got)
	}
}

func TestRunGuardrails_Conversion(t *testing.T) {
	got := RunGuardrails{SandboxProvisionAttempts: 4, SandboxProvisionBackoffSecs: 2, SandboxProvisionBudgetSecs: 90, WaitRearmPause: 20}.guardrails()
	want := Guardrails{SandboxProvisionAttempts: 4, SandboxProvisionBackoff: 2 * time.Second, SandboxProvisionBudget: 90 * time.Second, WaitRearmPause: 20}
	if got != want {
		t.Errorf("guardrails() = %+v, want %+v", got, want)
	}
}

// The kora-agents client and this server keep separate request structs; the
// guardrails must survive the trip between them.
func TestRunGuardrails_WireMatchesTheClient(t *testing.T) {
	sent := smclient.CreateSessionRequest{RunID: "r", Guardrails: smclient.RunGuardrails{
		SandboxProvisionAttempts: 1, SandboxProvisionBackoffSecs: 2, SandboxProvisionBudgetSecs: 3,
		RepeatedCallWarn: 4, RepeatedCallPause: 5, WaitRearmWarn: 6, WaitRearmPause: 7,
	}}
	raw, err := json.Marshal(sent)
	if err != nil {
		t.Fatal(err)
	}
	var got CreateSessionRequest
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	want := RunGuardrails{1, 2, 3, 4, 5, 6, 7}
	if got.Guardrails != want {
		t.Errorf("server read %+v from %s", got.Guardrails, raw)
	}
}

// A lost sandbox that had a sandbox folder says the folder went with it.
func TestSandboxLostMessage_SandboxFolder(t *testing.T) {
	tests := []struct {
		name   string
		folder string
		want   string
	}{
		{"no sandbox folder", "", "Files under {ws} are intact."},
		{"sandbox folder", "pod-uid", "The sandbox folder {ws}/sandbox was lost with the sandbox. Other files under {ws} are intact."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg, ws := newTestRegistry(t, &failingNotifier{})
			hostSession(reg, "run-1")
			reg.sessions["run-1"].sandbox.Store(Sandbox{Endpoint: "10.0.0.1:50051", ExecToken: "t", Folder: tt.folder})
			workspace := filepath.Join(ws, "run-1")
			if err := os.MkdirAll(workspace, 0o700); err != nil {
				t.Fatal(err)
			}

			want := strings.ReplaceAll(tt.want, "{ws}", workspace)
			if got := reg.sandboxLostMessage("run-1"); !strings.Contains(got, want) {
				t.Errorf("lost message = %q, want it to contain %q", got, want)
			}
		})
	}
}

// setGuardrails replaces the registry's fallback thresholds for a test.
func setGuardrails(reg *Registry, g Guardrails) {
	reg.guardrails = g.withDefaults()
}

// A sandbox no node can place names the scheduler's reason to the user and the agent.
func TestProvisionSandbox_LostUnschedulableCarriesReason(t *testing.T) {
	reason := "0/3 nodes are available: 3 Insufficient cpu."
	n := &failingNotifier{failures: 100, failWith: &unschedulableError{reason: reason}}
	reg, _ := newTestRegistry(t, n)
	setGuardrails(reg, fastGuardrails())
	hostSession(reg, "run-1")
	reg.sessions["run-1"].runner = newStubRunner(nil)

	if _, err := reg.ProvisionSandbox(context.Background(), "run-1", "", false); !errors.Is(err, ErrSandboxLost) {
		t.Fatalf("err = %v, want ErrSandboxLost", err)
	}
	if len(n.runErrors) != 1 || !strings.Contains(n.runErrors[0].Message, reason) {
		t.Fatalf("run errors = %v, want the scheduler's reason", n.runErrors)
	}
	if got := reg.sandboxLostMessage("run-1"); !strings.Contains(got, reason) {
		t.Errorf("lost message = %q, want the scheduler's reason", got)
	}
}

// The scheduler's reason survives wrapping and is read from the typed error, never from its text.
func TestUnschedulableReason(t *testing.T) {
	reason := "0/3 nodes are available: 3 Insufficient cpu."
	wrapped := fmt.Errorf("%w: %w", ErrSandboxLost, fmt.Errorf("provision sandbox after 3 attempt(s): %w", &unschedulableError{reason: reason}))
	if got := unschedulableReason(wrapped); got != reason {
		t.Errorf("wrapped reason = %q, want %q", got, reason)
	}
	if !errors.Is(wrapped, ErrSandboxUnschedulable) {
		t.Error("wrapped error does not match ErrSandboxUnschedulable")
	}
	if got := unschedulableReason(fmt.Errorf("%w: %s", ErrSandboxUnschedulable, reason)); got != "" {
		t.Errorf("untyped reason = %q, want empty", got)
	}
}

// A pod that never became ready names its state in the failed status event and the sandbox_lost message.
func TestProvisionSandbox_LostNotReadyCarriesDetail(t *testing.T) {
	detail := "phase Pending; container istio-proxy waiting: PodInitializing"
	n := &failingNotifier{failures: 100, failWith: &notReadyError{detail: detail}}
	reg, _ := newTestRegistry(t, n)
	setGuardrails(reg, fastGuardrails())
	hostSession(reg, "run-1")
	reg.sessions["run-1"].runner = newStubRunner(nil)

	if _, err := reg.ProvisionSandbox(context.Background(), "run-1", "", false); !errors.Is(err, ErrSandboxLost) {
		t.Fatalf("err = %v, want ErrSandboxLost", err)
	}
	if len(n.runErrors) != 1 || !strings.Contains(n.runErrors[0].Message, "The sandbox pod did not become ready: "+detail+".") {
		t.Fatalf("run errors = %v, want the pod's state", n.runErrors)
	}
	if got := reg.sandboxLostMessage("run-1"); !strings.Contains(got, detail) {
		t.Errorf("lost message = %q, want the pod's state", got)
	}
	var found bool
	for _, st := range n.statuses {
		if st.Phase == SandboxPhaseFailed && st.Message == "sandbox pod did not become ready: "+detail {
			found = true
		}
	}
	if !found {
		t.Errorf("no sandbox_status failed event carried the detail; statuses %v", n.statuses)
	}
}

// The unschedulable cause reads as it did before.
func TestSandboxLostCause_Unschedulable(t *testing.T) {
	got := sandboxLostCause(&unschedulableError{reason: "x"})
	if got != "The cluster has no node that can run it: x" {
		t.Errorf("cause = %q", got)
	}
}
