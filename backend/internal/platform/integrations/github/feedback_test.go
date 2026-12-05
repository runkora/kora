package github

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

func TestFeedbackOrigin(t *testing.T) {
	repo := `"repository": {"id": 42, "full_name": "example-org/api"}, "sender": {"login": "octocat"}`
	tests := []struct {
		event, body string
		want        *integrations.Origin
	}{
		{"pull_request", `{` + repo + `, "pull_request": {"number": 7, "head": {"sha": "abc123"}}}`, &integrations.Origin{
			Kind: integrations.OriginCheck, Subject: "42#7",
			Fields: map[string]string{"repository": "example-org/api", "sender": "octocat", "head_sha": "abc123", "id": "7"},
		}},
		{"pull_request_review", `{` + repo + `, "pull_request": {"number": 7, "head": {"sha": "abc123"}}}`, &integrations.Origin{
			Kind: integrations.OriginCheck, Subject: "42#7",
			Fields: map[string]string{"repository": "example-org/api", "sender": "octocat", "head_sha": "abc123", "id": "7"},
		}},
		{"issues", `{` + repo + `, "issue": {"number": 9}}`, &integrations.Origin{
			Kind: integrations.OriginReaction, Subject: "42/issues/9",
			Fields: map[string]string{"repository": "example-org/api", "sender": "octocat", "on": "/issues/{id}/reactions", "id": "9"},
		}},
		{"issue_comment", `{` + repo + `, "issue": {"number": 9}, "comment": {"id": 1001}}`, &integrations.Origin{
			Kind: integrations.OriginReaction, Subject: "42/issue_comment/1001",
			Fields: map[string]string{"repository": "example-org/api", "sender": "octocat", "on": "/issues/comments/{id}/reactions", "id": "1001"},
		}},
		{"pull_request_review_comment", `{` + repo + `, "comment": {"id": 2002}}`, &integrations.Origin{
			Kind: integrations.OriginReaction, Subject: "42/pull_request_review_comment/2002",
			Fields: map[string]string{"repository": "example-org/api", "sender": "octocat", "on": "/pulls/comments/{id}/reactions", "id": "2002"},
		}},
		{"push", `{` + repo + `, "after": "abc123"}`, nil},
		{"check_run", `{` + repo + `, "check_run": {"id": 1}}`, nil},
		{"pull_request", `{` + repo + `, "pull_request": {"number": 7}}`, nil},
		{"issue_comment", `{"issue": {"number": 9}, "comment": {"id": 1001}}`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.event, func(t *testing.T) {
			got, ok := definition{}.Origin(tt.event, decodeBody([]byte(tt.body)))
			if tt.want == nil {
				if ok {
					t.Fatalf("Origin = %+v, want none", got)
				}
				return
			}
			if !ok || got.Kind != tt.want.Kind || got.Subject != tt.want.Subject || !mapsEqual(got.Fields, tt.want.Fields) {
				t.Errorf("Origin = %+v, %v, want %+v", got, ok, *tt.want)
			}
		})
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func run(id, agent string, phase integrations.Phase, outcome integrations.Outcome) integrations.RunState {
	return integrations.RunState{RunID: id, Agent: agent, URL: "https://console.example/agents/" + agent + "/runs/" + id, Phase: phase, Outcome: outcome}
}

func TestCheckRun(t *testing.T) {
	tests := []struct {
		name                      string
		runs                      []integrations.RunState
		status, conclusion, title string
		stop                      bool
	}{
		{"queued", []integrations.RunState{run("r1", "rev", integrations.PhaseQueued, "")}, "queued", "", "Queued", false},
		{"working", []integrations.RunState{run("r1", "rev", integrations.PhaseWorking, integrations.OutcomeSuccess)}, "in_progress", "", "Working", true},
		{"waiting", []integrations.RunState{run("r1", "rev", integrations.PhaseWaiting, integrations.OutcomeSuccess)}, "completed", "success", "Waiting for a reply", false},
		{"waiting after an errored turn", []integrations.RunState{run("r1", "rev", integrations.PhaseWaiting, integrations.OutcomeFailure)}, "completed", "failure", "Waiting for a reply", false},
		{"succeeded", []integrations.RunState{run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeSuccess)}, "completed", "success", "Succeeded", false},
		{"failed", []integrations.RunState{run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeFailure)}, "completed", "failure", "Failed", false},
		{"budget", []integrations.RunState{run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeActionRequired)}, "completed", "action_required", "Needs attention", false},
		{"cancelled", []integrations.RunState{run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeCancelled)}, "completed", "cancelled", "Cancelled", false},
		{"cancelled beside a success", []integrations.RunState{
			run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeCancelled), run("r2", "rev", integrations.PhaseEnded, integrations.OutcomeSuccess),
		}, "completed", "success", "Succeeded", false},
		{"one run still working", []integrations.RunState{
			run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeFailure), run("r2", "rev", integrations.PhaseWorking, integrations.OutcomeSuccess),
		}, "in_progress", "", "Working", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := checkRun("origin-1", tt.runs)
			if got.Status != tt.status || got.Conclusion != tt.conclusion || got.Output.Title != tt.title {
				t.Errorf("checkRun = %s/%s %q, want %s/%s %q", got.Status, got.Conclusion, got.Output.Title, tt.status, tt.conclusion, tt.title)
			}
			if (len(got.Actions) == 1 && got.Actions[0] == stopAction) != tt.stop || (!tt.stop && len(got.Actions) != 0) {
				t.Errorf("actions = %+v, want stop %v", got.Actions, tt.stop)
			}
			latest := tt.runs[len(tt.runs)-1]
			if got.ExternalID != "origin-1/"+latest.RunID || got.DetailsURL != latest.URL {
				t.Errorf("external_id %q details_url %q, want the latest run", got.ExternalID, got.DetailsURL)
			}
		})
	}
}

func TestCheckSummary(t *testing.T) {
	r := run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeSuccess)
	r.Summary, r.Cost = "Reviewed the change.", "$0.0420"
	got := checkSummary([]integrations.RunState{r})
	want := "Reviewed the change.\n\nCost: $0.0420\n\n[View the run](" + r.URL + ")"
	if got != want {
		t.Errorf("checkSummary = %q, want %q", got, want)
	}
	if strings.ContainsRune(got, '—') {
		t.Error("summary carries an em dash")
	}
}

// standIn is a GitHub API that records each request and answers with status.
type standIn struct {
	mu       sync.Mutex
	requests []string
	bodies   []map[string]any
	status   int
	header   http.Header
}

func (s *standIn) serve(t *testing.T) (*httptest.Server, integrations.Writer) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		var doc map[string]any
		_ = json.Unmarshal(body, &doc)
		s.requests = append(s.requests, r.Method+" "+r.URL.Path)
		s.bodies = append(s.bodies, doc)
		maps.Copy(w.Header(), s.header)
		if s.status != 0 {
			w.WriteHeader(s.status)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id": 555, "check_suite": {"id": 900}}`))
	}))
	t.Cleanup(srv.Close)
	return srv, integrations.Writer{Token: "tok", APIURL: srv.URL, Client: srv.Client(), Product: "Example Agents", Logger: logging.NewLoggerWithOutput(io.Discard)}
}

func checkOrigin(created map[string]string) integrations.Origin {
	return integrations.Origin{
		ID: "o1", Kind: integrations.OriginCheck, Subject: "42#7", Created: created,
		Fields: map[string]string{"repository": "example-org/api", "head_sha": "abc123", "id": "7"},
	}
}

func TestCheckRunTargetsTheWorkingRun(t *testing.T) {
	working, done := run("r1", "rev", integrations.PhaseWorking, integrations.OutcomeSuccess), run("r2", "rev", integrations.PhaseEnded, integrations.OutcomeSuccess)
	if got := checkRun("o1", []integrations.RunState{working, done}); got.ExternalID != "o1/r1" || got.DetailsURL != working.URL {
		t.Errorf("check run with a working run = %s %s, want the working run", got.ExternalID, got.DetailsURL)
	}
	if got := checkRun("o1", []integrations.RunState{done, run("r3", "rev", integrations.PhaseEnded, integrations.OutcomeFailure)}); got.ExternalID != "o1/r3" {
		t.Errorf("check run with no working run = %s, want the latest run", got.ExternalID)
	}
}

func TestActionAndCheck(t *testing.T) {
	checkRun := func(action, identifier string) string {
		return `{"action":"` + action + `","requested_action":{"identifier":"` + identifier + `"},"check_run":{"external_id":"o1/r1"}}`
	}
	tests := []struct {
		name, event, body string
		action            *integrations.Action
		check             integrations.CheckRef
	}{
		{"stop", "check_run", checkRun("requested_action", "stop"), &integrations.Action{Kind: integrations.ActionStop, Target: "o1/r1"}, integrations.CheckRef{ExternalID: "o1/r1"}},
		{"re-run", "check_run", checkRun("rerequested", ""), &integrations.Action{Kind: integrations.ActionRerun, Target: "o1/r1"}, integrations.CheckRef{ExternalID: "o1/r1"}},
		{"another button", "check_run", checkRun("requested_action", "fix"), nil, integrations.CheckRef{ExternalID: "o1/r1"}},
		{"a completed check run", "check_run", checkRun("completed", ""), nil, integrations.CheckRef{ExternalID: "o1/r1"}},
		{"a check run with no external id", "check_run", `{"action":"rerequested","check_run":{"id":1}}`, nil, integrations.CheckRef{}},
		{"a check suite", "check_suite", `{"action":"completed","check_suite":{"id":900}}`, nil, integrations.CheckRef{Suite: "900"}},
		{"a pull request", "pull_request", checkRun("rerequested", ""), nil, integrations.CheckRef{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := decodeBody([]byte(tt.body))
			action, ok := definition{}.Action(tt.event, doc)
			if ok != (tt.action != nil) || (ok && action != *tt.action) {
				t.Errorf("Action = %+v, %v, want %+v", action, ok, tt.action)
			}
			check, ok := definition{}.Check(tt.event, doc)
			if check != tt.check || ok != (tt.check != integrations.CheckRef{}) {
				t.Errorf("Check = %+v, %v, want %+v", check, ok, tt.check)
			}
		})
	}
}

func TestReportChecks(t *testing.T) {
	s := &standIn{}
	_, w := s.serve(t)
	state := integrations.OriginState{Runs: []integrations.RunState{
		run("r1", "rev", integrations.PhaseQueued, ""), run("r2", "triage", integrations.PhaseWorking, integrations.OutcomeSuccess),
	}}
	got, err := definition{}.Report(context.Background(), w, checkOrigin(nil), state)
	if err != nil {
		t.Fatalf("Report: %v", err)
	}
	if got.Created["check/rev"] != "555" || got.Created["check/triage"] != "555" || got.Created[integrations.CreatedCheckSuite] != "900" {
		t.Errorf("Created = %v, want a check run per agent and their check suite", got.Created)
	}
	if s.bodies[0]["name"] != "Example Agents / rev" || s.bodies[0]["head_sha"] != "abc123" || s.bodies[0]["external_id"] != "o1/r1" {
		t.Errorf("first check run = %v", s.bodies[0])
	}

	// A later state updates the agent's check run.
	state.Runs[0].Phase, state.Runs[0].Outcome = integrations.PhaseEnded, integrations.OutcomeSuccess
	if _, err := (definition{}).Report(context.Background(), w, got, state); err != nil {
		t.Fatalf("Report: %v", err)
	}
	if last := s.requests[len(s.requests)-2]; last != "PATCH /repos/example-org/api/check-runs/555" {
		t.Errorf("update request = %q", last)
	}
}

func TestReportSuperseded(t *testing.T) {
	s := &standIn{}
	_, w := s.serve(t)
	origin := checkOrigin(map[string]string{"check/rev": "11", "check/done": "12", "check/other": "13"})
	state := integrations.OriginState{SupersededBy: "def456", SupersededAgents: []string{"rev", "done", "never"}, Runs: []integrations.RunState{
		run("r1", "rev", integrations.PhaseWorking, integrations.OutcomeSuccess),
		run("r2", "done", integrations.PhaseEnded, integrations.OutcomeSuccess),
		run("r3", "never", integrations.PhaseQueued, ""),
		run("r4", "other", integrations.PhaseWorking, integrations.OutcomeSuccess),
	}}
	got, err := definition{}.Report(context.Background(), w, origin, state)
	if err != nil {
		t.Fatalf("Report: %v", err)
	}
	want := []string{"PATCH /repos/example-org/api/check-runs/11", "PATCH /repos/example-org/api/check-runs/13"}
	if strings.Join(s.requests, ",") != strings.Join(want, ",") {
		t.Fatalf("requests = %v, want the superseded working check run and the other agent's update", s.requests)
	}
	out, _ := s.bodies[0]["output"].(map[string]any)
	if s.bodies[0]["conclusion"] != "skipped" || out["summary"] != "Superseded by `def456`" || s.bodies[1]["status"] != "in_progress" {
		t.Errorf("bodies = %v", s.bodies)
	}

	// A superseded check run gets no later write.
	state.Runs[0].Phase = integrations.PhaseEnded
	if _, err := (definition{}).Report(context.Background(), w, got, state); err != nil {
		t.Fatal(err)
	}
	if len(s.requests) != 3 || s.requests[2] != "PATCH /repos/example-org/api/check-runs/13" {
		t.Errorf("requests = %v, want only the other agent's check run", s.requests)
	}
}

func TestReportReaction(t *testing.T) {
	s := &standIn{}
	_, w := s.serve(t)
	origin := integrations.Origin{ID: "o1", Kind: integrations.OriginReaction, Fields: map[string]string{
		"repository": "example-org/api", "on": "/issues/comments/{id}/reactions", "id": "1001",
	}}
	working := integrations.OriginState{Runs: []integrations.RunState{run("r1", "rev", integrations.PhaseWorking, integrations.OutcomeSuccess)}}
	got, err := definition{}.Report(context.Background(), w, origin, working)
	if err != nil || got.Created["reaction"] != "555" || got.Created["reaction_content"] != "eyes" {
		t.Fatalf("Report = %v, %v", got.Created, err)
	}
	// The same reaction again writes nothing.
	if _, err := (definition{}).Report(context.Background(), w, got, working); err != nil || len(s.requests) != 1 {
		t.Fatalf("requests = %v, %v", s.requests, err)
	}
	done := integrations.OriginState{Runs: []integrations.RunState{run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeFailure)}}
	if got, err = (definition{}).Report(context.Background(), w, got, done); err != nil {
		t.Fatalf("Report: %v", err)
	}
	want := []string{
		"POST /repos/example-org/api/issues/comments/1001/reactions",
		"DELETE /repos/example-org/api/issues/comments/1001/reactions/555",
		"POST /repos/example-org/api/issues/comments/1001/reactions",
	}
	if strings.Join(s.requests, ",") != strings.Join(want, ",") || s.bodies[2]["content"] != "confused" || got.Created["reaction_content"] != "confused" {
		t.Errorf("requests = %v, last body %v", s.requests, s.bodies[2])
	}
}

func TestReportErrorClasses(t *testing.T) {
	tests := []struct {
		status int
		header http.Header
		want   error
	}{
		{http.StatusInternalServerError, nil, integrations.ErrFeedbackUnavailable},
		{http.StatusTooManyRequests, http.Header{"Retry-After": {"30"}}, integrations.ErrFeedbackRateLimited},
		{http.StatusForbidden, nil, integrations.ErrFeedbackForbidden},
		{http.StatusNotFound, nil, integrations.ErrFeedbackNotFound},
	}
	for _, tt := range tests {
		s := &standIn{status: tt.status, header: tt.header}
		_, w := s.serve(t)
		state := integrations.OriginState{Runs: []integrations.RunState{run("r1", "rev", integrations.PhaseQueued, "")}}
		_, err := definition{}.Report(context.Background(), w, checkOrigin(nil), state)
		if !errors.Is(err, tt.want) {
			t.Errorf("status %d: err = %v, want %v", tt.status, err, tt.want)
		}
		var ra *integrations.RetryAfterError
		if tt.header != nil && (!errors.As(err, &ra) || ra.After.Seconds() != 30) {
			t.Errorf("status %d: err = %v, want a 30s Retry-After", tt.status, err)
		}
	}
}
