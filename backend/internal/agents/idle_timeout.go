package agents

import "errors"

// MaxIdleTimeoutSecs is the longest idle timeout an agent or a trigger may set: one day.
const MaxIdleTimeoutSecs = 86400

// ErrInvalidIdleTimeout rejects an agent idle timeout outside 0 to 86400 seconds. Zero leaves it unset.
var ErrInvalidIdleTimeout = errors.New("idle_timeout_secs must be between 1 and 86400")

// validIdleTimeout reports whether secs is a value an agent may store: zero (unset) or 1 to 86400.
func validIdleTimeout(secs int) bool {
	return secs >= 0 && secs <= MaxIdleTimeoutSecs
}

// IdleTimeouts are the install's idle timeouts, in seconds, from the chart's
// agents.idleTimeout values. A zero field leaves the choice to the
// session-manager's own default.
type IdleTimeouts struct {
	// Manual applies to a run a person or another agent started, and to a trigger run once a
	// person messages it, unless the agent sets its own.
	Manual int
	// Trigger applies to a run a trigger started, until a person messages it.
	Trigger int
}

// ForRun is the timeout a run starts with: the one its trigger set, else the
// agent's own (agentSecs, zero when unset), else the install's trigger timeout
// when a trigger started it, and the manual one otherwise.
func (t IdleTimeouts) ForRun(startedBy *StartedByTrigger, agentSecs int) int {
	if startedBy != nil && startedBy.IdleTimeoutSecs > 0 {
		return startedBy.IdleTimeoutSecs
	}
	if agentSecs > 0 {
		return agentSecs
	}
	if startedBy != nil {
		return t.Trigger
	}
	return t.Manual
}

// ForPersonMessage is the timeout a run takes when a person messages it. A
// message from a person is a manual turn, so a trigger run moves to the agent's
// own timeout, else the manual one. A run a person or another agent started
// already has its timeout, so it returns zero: nothing to change.
func (t IdleTimeouts) ForPersonMessage(startedBy *StartedByTrigger, agentSecs int) int {
	if startedBy == nil {
		return 0
	}
	if agentSecs > 0 {
		return agentSecs
	}
	return t.Manual
}
