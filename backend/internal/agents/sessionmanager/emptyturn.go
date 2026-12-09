package sessionmanager

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/runkora/kora/backend/internal/platform/events"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// emptyTurnPrompt is sent once when a turn ends with no text and no tool call.
const emptyTurnPrompt = "Your last turn ended without a tool call or a final answer. Continue from where you stopped."

// truncatedToolPrompt is sent when a turn's tool call arrived without its
// arguments. A provider can truncate the streamed arguments, leaving the call
// with none, so the tool fails and the turn ends with no output. The model then
// retries the call with the arguments it meant to send.
const truncatedToolPrompt = "Your last tool call arrived without its arguments and failed. Retry that tool call with the complete arguments."

// maxTruncatedRetries bounds how many times a turn whose tool call lost its
// input is retried. A harness that keeps truncating would otherwise retry
// forever; past the bound the turn is treated as empty.
const maxTruncatedRetries = 2

type emptyTurnVerdict int

const (
	emptyTurnOK    emptyTurnVerdict = iota
	emptyTurnRetry                  // a tool call lost its input: retry the turn
	emptyTurnReprompt
	emptyTurnFail
	emptyTurnErrored // the turn ended with a run_error and no output
)

// emptyTurnGuard finds turns whose last model response wrote no text and
// called no tool. Some providers end a turn that way, which leaves the run idle
// with no error. It reads the standard event stream, so it covers every runtime.
//
// A tool call whose input never arrived is a cut-off response, not an empty one.
// The guard confirms it from the errored result, since a tool that takes no
// arguments legitimately receives an empty input, and retries the turn before it
// counts as empty.
type emptyTurnGuard struct {
	output     bool // the model's current response wrote text or called a tool
	ended      bool // the turn already ended with a run_error or a stop
	runError   bool // the turn ended with a run_error
	reprompted bool // the previous turn ended empty and was re-prompted
	// truncatedCalls maps a main-thread call's id to its name while the call's
	// input is empty and its result is pending. An errored result confirms the
	// input was lost.
	truncatedCalls map[string]string
	truncated      bool   // this turn called a tool whose input was lost and it errored
	truncatedTool  string // the name of the first such call this turn
	retryTool      string // the tool named in the retry prompt now being sent
	retries        int    // turns retried for a lost tool input

	// blankIsEmpty makes whitespace-only text no output, wherever it falls in
	// the turn. It is set for a triggered run, which has no person to see the
	// turn end.
	blankIsEmpty bool
	// last describes the turn that just ended, for the log.
	last turnSummary
}

// turnSummary is what the guard saw of a turn that ended.
type turnSummary struct {
	output     bool
	ended      bool
	reprompted bool // the turn before it was re-prompted
	verdict    emptyTurnVerdict
}

func (v emptyTurnVerdict) String() string {
	switch v {
	case emptyTurnOK:
		return "ok"
	case emptyTurnRetry:
		return "retry"
	case emptyTurnReprompt:
		return "reprompt"
	case emptyTurnFail:
		return "fail"
	case emptyTurnErrored:
		return "errored"
	}
	return "unknown"
}

// observe records one event and returns the verdict at message_stop.
func (g *emptyTurnGuard) observe(ev Event) emptyTurnVerdict {
	switch ev.Type {
	case EventTypeTextDelta, EventTypeTextBlock:
		if !g.blankIsEmpty || !isBlankText(ev) {
			g.output = true
		}
	case EventTypeToolUse:
		g.observeToolUse(ev)
	case EventTypeMessageComplete:
		g.observeMessageComplete(ev)
	case EventTypeToolResult:
		g.observeToolResult(ev)
	case EventTypeRunError:
		g.runError = true
		fallthrough
	case EventTypeTurnStopped:
		g.ended = true
	case EventTypeMessageStop:
		return g.endTurn()
	}
	return emptyTurnOK
}

// observeToolUse records a main-thread tool call, keeping the id of one whose
// input is empty until its result says whether the input was lost.
func (g *emptyTurnGuard) observeToolUse(ev Event) {
	var p ToolUsePayload
	// A subagent's calls are not the main model's response.
	if json.Unmarshal(ev.Payload, &p) != nil || p.ParentToolUseID != "" {
		return
	}
	g.output = true
	if p.ID == "" || !isEmptyToolInput(p.Input) {
		return
	}
	if g.truncatedCalls == nil {
		g.truncatedCalls = make(map[string]string)
	}
	g.truncatedCalls[p.ID] = p.Name
}

// isBlankText reports a text event whose text is only whitespace. A model can
// end a turn with an empty text block, which is no answer. A triggered run
// counts such text as no output.
func isBlankText(ev Event) bool {
	var p struct {
		Delta   string `json:"delta"`
		Content string `json:"content"`
	}
	if json.Unmarshal(ev.Payload, &p) != nil {
		return false
	}
	return strings.TrimSpace(p.Delta+p.Content) == ""
}

func (g *emptyTurnGuard) observeMessageComplete(ev Event) {
	var p MessageCompletePayload
	if json.Unmarshal(ev.Payload, &p) == nil && p.Text != "" && (!g.blankIsEmpty || strings.TrimSpace(p.Text) != "") {
		g.output = true
	}
}

// observeToolResult records a main-thread tool result, which starts the model's
// next response.
func (g *emptyTurnGuard) observeToolResult(ev Event) {
	var p ToolResultPayload
	if json.Unmarshal(ev.Payload, &p) != nil || p.ParentToolUseID != "" {
		return
	}
	g.output = false
	g.confirmTruncatedCall(p)
}

// confirmTruncatedCall marks the turn truncated when an empty-input call failed.
// A successful call with an empty input is a tool that takes no arguments, so it
// is no evidence the response was cut off.
func (g *emptyTurnGuard) confirmTruncatedCall(p ToolResultPayload) {
	name, ok := g.truncatedCalls[p.ToolUseID]
	if !ok {
		return
	}
	delete(g.truncatedCalls, p.ToolUseID)
	if !p.IsError {
		return
	}
	g.truncated = true
	if g.truncatedTool == "" {
		g.truncatedTool = name
	}
}

func (g *emptyTurnGuard) endTurn() emptyTurnVerdict {
	v := g.decide()
	g.last.verdict = v
	return v
}

func (g *emptyTurnGuard) decide() emptyTurnVerdict {
	g.last = turnSummary{output: g.output, ended: g.ended, reprompted: g.reprompted}
	empty := !g.output && !g.ended
	errored := g.runError && !g.output
	truncated := g.truncated
	tool := g.truncatedTool
	g.output, g.ended, g.runError = false, false, false
	g.truncated, g.truncatedTool, g.truncatedCalls = false, "", nil
	switch {
	case errored:
		return emptyTurnErrored
	case truncated && empty && g.retries < maxTruncatedRetries:
		// A cut-off call is not an empty turn, so it does not consume the
		// re-prompt that an empty turn would.
		g.retries++
		g.reprompted = false
		g.retryTool = tool
		return emptyTurnRetry
	case !empty:
		g.reprompted = false
		g.retries = 0
		return emptyTurnOK
	case g.reprompted:
		return emptyTurnFail
	default:
		g.reprompted = true
		return emptyTurnReprompt
	}
}

// uncountRetry gives back an attempt whose retry could not be sent.
func (g *emptyTurnGuard) uncountRetry() {
	if g.retries > 0 {
		g.retries--
	}
}

// isEmptyToolInput reports whether a call carries no arguments: no bytes, null,
// or an empty object. A provider that truncates the streamed arguments leaves
// the call this way.
func isEmptyToolInput(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return true
	}
	var m map[string]json.RawMessage
	return json.Unmarshal(trimmed, &m) == nil && len(m) == 0
}

// turnEnds observes ev for the empty-turn guard. It reports whether ev ends the
// turn and leaves the run idle. A retried or re-prompted turn goes on and a
// failed one closes.
func (reg *Registry) turnEnds(ctx context.Context, s *session, ev Event) bool {
	if !isStatusEvent(ev.Type) {
		s.held.Store(false)
		s.activity.Add(1)
	}
	s.emptyTurns.blankIsEmpty = s.triggered.Load()
	verdict := s.emptyTurns.observe(ev)
	if ev.Type == EventTypeMessageStop {
		last := s.emptyTurns.last
		reg.logger.Info(ctx, "Turn ended",
			logging.Field{Key: "run_id", Value: s.runID},
			logging.Field{Key: "verdict", Value: verdict.String()},
			logging.Field{Key: "output", Value: last.output},
			logging.Field{Key: "ended", Value: last.ended},
			logging.Field{Key: "reprompted", Value: last.reprompted},
			logging.Field{Key: "triggered", Value: s.triggered.Load()},
		)
	}
	switch verdict {
	case emptyTurnRetry:
		tool := s.emptyTurns.retryTool
		s.emptyTurns.retryTool = ""
		if reg.retryTruncatedTurn(ctx, s, tool) {
			return false
		}
		// No retry reached the agent, so the next turn that needs one gets it.
		s.emptyTurns.uncountRetry()
		s.emptyTurns.reprompted = false
	case emptyTurnReprompt:
		if reg.repromptEmptyTurn(ctx, s) {
			return false
		}
		// No re-prompt reached the agent, so the next empty turn gets one.
		s.emptyTurns.reprompted = false
	case emptyTurnFail:
		reg.failEmptyTurn(ctx, s)
		return false
	case emptyTurnErrored:
		// Only a trigger run fails. A person can answer the error in the idle session.
		if s.triggered.Load() {
			reg.failErroredTurn(ctx, s)
			return false
		}
	}
	// A turn that ends with work still running is not an idle one.
	if ev.Type != EventTypeMessageStop {
		return false
	}
	if reg.holdForWork(ctx, s) {
		s.held.Store(true)
		return false
	}
	return true
}

// retryTruncatedTurn asks the agent to retry the tool call whose input was lost.
// It reports whether the prompt was sent.
func (reg *Registry) retryTruncatedTurn(ctx context.Context, s *session, tool string) bool {
	reg.logger.Warn(ctx, "Agent tool call lost its input, retrying the turn",
		logging.Field{Key: "run_id", Value: s.runID},
		logging.Field{Key: "tool", Value: tool},
	)
	msg := truncatedToolPrompt
	if tool != "" {
		msg = fmt.Sprintf("Your last tool call (%s) arrived without its arguments and failed. Retry that tool call with the complete arguments.", tool)
	}
	if err := s.runner.Send(ctx, msg); err != nil {
		reg.logger.Warn(ctx, "Failed to retry a turn whose tool call lost its input",
			logging.Field{Key: "run_id", Value: s.runID},
			logging.Field{Key: "error", Value: err.Error()},
		)
		return false
	}
	return true
}

// repromptEmptyTurn asks the agent to continue after an empty turn. It reports
// whether the prompt was sent.
func (reg *Registry) repromptEmptyTurn(ctx context.Context, s *session) bool {
	reg.logger.Warn(ctx, "Agent turn ended empty, re-prompting",
		logging.Field{Key: "run_id", Value: s.runID},
	)
	if err := s.runner.Send(ctx, emptyTurnPrompt); err != nil {
		reg.logger.Warn(ctx, "Failed to re-prompt after an empty turn",
			logging.Field{Key: "run_id", Value: s.runID},
			logging.Field{Key: "error", Value: err.Error()},
		)
		return false
	}
	return true
}

// failEmptyTurn closes the session so teardown ends the run failed with empty_turn.
func (reg *Registry) failEmptyTurn(ctx context.Context, s *session) {
	reg.logger.Error(ctx, "Agent turn ended empty after a re-prompt, failing the run",
		logging.Field{Key: "run_id", Value: s.runID},
	)
	s.failure.Store(&RunErrorPayload{
		Code:    events.RunErrorEmptyTurn,
		Message: "The agent repeatedly ended its turns without a tool call or a final answer.",
	})
	s.cancel()
	_ = s.runner.Close()
}

// failErroredTurn closes the session so teardown ends the run failed. The
// runner already reported the turn's run_error, so teardown sends no other.
func (reg *Registry) failErroredTurn(ctx context.Context, s *session) {
	reg.logger.Error(ctx, "Agent turn ended empty after a run error, failing the run",
		logging.Field{Key: "run_id", Value: s.runID},
	)
	s.failureSent.Store(true)
	s.cancel()
	_ = s.runner.Close()
}

// reportFailure records the run_error for a run that failed when its session
// closed, unless the run already reported it.
func (reg *Registry) reportFailure(ctx context.Context, s *session) {
	if s.failureSent.Load() {
		return
	}
	f := RunErrorPayload{Code: events.RunErrorSubprocessExit, Message: "Agent process exited unexpectedly"}
	if p := s.failure.Load(); p != nil {
		f = *p
	}
	reg.emitRunError(ctx, s.runID, f.Code, f.Message)
}
