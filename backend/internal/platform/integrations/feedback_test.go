package integrations

import "testing"

func TestReaction(t *testing.T) {
	run := func(phase Phase, outcome Outcome) RunState { return RunState{Phase: phase, Outcome: outcome} }
	working := run(PhaseWorking, OutcomeSuccess)
	waiting := run(PhaseWaiting, OutcomeSuccess)
	failed := run(PhaseEnded, OutcomeFailure)
	paused := run(PhaseEnded, OutcomeActionRequired)
	done := run(PhaseEnded, OutcomeSuccess)
	cancelled := run(PhaseEnded, OutcomeCancelled)
	tests := []struct {
		name string
		runs []RunState
		want ReactionState
	}{
		{"working wins", []RunState{failed, waiting, working}, ReactionWorking},
		{"queued is working", []RunState{run(PhaseQueued, ""), done}, ReactionWorking},
		{"waiting comes before failed", []RunState{failed, waiting}, ReactionWaiting},
		{"failed", []RunState{done, failed}, ReactionFailed},
		{"action required is failed", []RunState{done, paused}, ReactionFailed},
		{"succeeded counts cancelled", []RunState{done, cancelled}, ReactionSucceeded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Reaction(tt.runs); got != tt.want {
				t.Errorf("Reaction = %q, want %q", got, tt.want)
			}
		})
	}
}
