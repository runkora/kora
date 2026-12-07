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

	ghclient "github.com/runkora/kora/backend/internal/platform/clients/github"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

func TestFeedbackOrigin(t *testing.T) {
	repo := `"repository": {"id": 42, "full_name": "example-org/api"}`
	pr := `{` + repo + `, "pull_request": {"number": 7, "updated_at": "2026-12-07T09:00:00Z", "head": {"sha": "abc123"}}`
	check := map[string]string{"repository": "example-org/api", "head_sha": "abc123", "id": "7"}
	tests := []struct {
		name, event, body string
		want              *integrations.Origin
	}{
		{"opened", "pull_request", pr + `, "action": "opened"}`, &integrations.Origin{Fields: check, Supersede: "42#7", Order: "2026-12-07T09:00:00Z"}},
		{"push", "pull_request", pr + `, "action": "synchronize"}`, &integrations.Origin{Fields: check, Supersede: "42#7", Replaces: true, Order: "2026-12-07T09:00:00Z"}},
		{"review", "pull_request_review", pr + `}`, &integrations.Origin{Fields: check, Supersede: "42#7", Order: "2026-12-07T09:00:00Z"}},
		{"issue", "issues", `{` + repo + `, "issue": {"number": 9}}`, &integrations.Origin{
			Fields: map[string]string{"repository": "example-org/api", "on": "/issues/{id}/reactions", "id": "9"},
		}},
		{"comment", "issue_comment", `{` + repo + `, "issue": {"number": 9}, "comment": {"id": 1001}}`, &integrations.Origin{
			Fields: map[string]string{"repository": "example-org/api", "on": "/issues/comments/{id}/reactions", "id": "1001"},
		}},
		{"review comment", "pull_request_review_comment", `{` + repo + `, "comment": {"id": 2002}}`, &integrations.Origin{
			Fields: map[string]string{"repository": "example-org/api", "on": "/pulls/comments/{id}/reactions", "id": "2002"},
		}},
		{"push event", "push", `{` + repo + `, "after": "abc123"}`, nil},
		{"check run", "check_run", `{` + repo + `, "check_run": {"id": 1}}`, nil},
		{"pull request with no head", "pull_request", `{` + repo + `, "pull_request": {"number": 7}}`, nil},
		{"no repository", "issue_comment", `{"issue": {"number": 9}, "comment": {"id": 1001}}`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := definition{}.Origin(tt.event, decodeBody([]byte(tt.body)))
			if tt.want == nil {
				if ok {
					t.Fatalf("Origin = %+v, want none", got)
				}
				return
			}
			if !ok || got.Supersede != tt.want.Supersede || got.Replaces != tt.want.Replaces || got.Order != tt.want.Order || !maps.Equal(got.Fields, tt.want.Fields) {
				t.Errorf("Origin = %+v, %v, want %+v", got, ok, *tt.want)
			}
		})
	}
}

func run(id, agent string, phase integrations.Phase, outcome integrations.Outcome) integrations.RunView {
	return integrations.RunView{RunID: id, Agent: agent, URL: "https://console.example/agents/" + agent + "/runs/" + id, Phase: phase, Outcome: outcome, Started: true}
}

func TestCheckRun(t *testing.T) {
	tests := []struct {
		name                      string
		runs                      []integrations.RunView
		status, conclusion, title string
		stop                      bool
		target                    string
	}{
		{"queued", []integrations.RunView{run("r1", "rev", integrations.PhaseQueued, "")}, "queued", "", "Queued", false, "r1"},
		{"working", []integrations.RunView{run("r1", "rev", integrations.PhaseWorking, integrations.OutcomeSuccess)}, "in_progress", "", "Working", true, "r1"},
		{"waiting", []integrations.RunView{run("r1", "rev", integrations.PhaseWaiting, integrations.OutcomeSuccess)}, "in_progress", "", "Waiting in Example Agents", false, "r1"},
		{"waiting after a failed turn", []integrations.RunView{run("r1", "rev", integrations.PhaseWaiting, integrations.OutcomeFailure)}, "in_progress", "", "Waiting in Example Agents", false, "r1"},
		{"waiting after a guardrail pause", []integrations.RunView{run("r1", "rev", integrations.PhaseWaiting, integrations.OutcomeActionRequired)}, "in_progress", "", "Waiting in Example Agents", false, "r1"},
		{"ended after a failed turn", []integrations.RunView{run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeFailure)}, "completed", "failure", "Failed", false, "r1"},
		{"one run waiting beside a newer ended run", []integrations.RunView{
			run("r1", "rev", integrations.PhaseWaiting, integrations.OutcomeSuccess), run("r2", "rev", integrations.PhaseEnded, integrations.OutcomeSuccess),
		}, "in_progress", "", "Waiting in Example Agents", false, "r1"},
		{"succeeded", []integrations.RunView{run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeSuccess)}, "completed", "success", "Succeeded", false, "r1"},
		{"failed", []integrations.RunView{run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeFailure)}, "completed", "failure", "Failed", false, "r1"},
		{"budget", []integrations.RunView{run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeActionRequired)}, "completed", "action_required", "Needs attention", false, "r1"},
		{"cancelled", []integrations.RunView{run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeCancelled)}, "completed", "cancelled", "Cancelled", false, "r1"},
		{"cancelled beside a success", []integrations.RunView{
			run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeCancelled), run("r2", "rev", integrations.PhaseEnded, integrations.OutcomeSuccess),
		}, "completed", "success", "Succeeded", false, "r2"},
		{"one run still working", []integrations.RunView{
			run("r1", "rev", integrations.PhaseWorking, integrations.OutcomeSuccess), run("r2", "rev", integrations.PhaseEnded, integrations.OutcomeFailure),
		}, "in_progress", "", "Working", true, "r1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := checkRun("origin-1", "Example Agents", tt.runs)
			if got.Status != tt.status || got.Conclusion != tt.conclusion || got.Output.Title != tt.title {
				t.Errorf("checkRun = %s/%s %q, want %s/%s %q", got.Status, got.Conclusion, got.Output.Title, tt.status, tt.conclusion, tt.title)
			}
			if (len(got.Actions) == 1 && got.Actions[0] == stopAction) != tt.stop || (!tt.stop && len(got.Actions) != 0) {
				t.Errorf("actions = %+v, want stop %v", got.Actions, tt.stop)
			}
			if got.ExternalID != "origin-1/"+tt.target || !strings.HasSuffix(got.DetailsURL, "/runs/"+tt.target) {
				t.Errorf("external_id %q details_url %q, want run %s", got.ExternalID, got.DetailsURL, tt.target)
			}
		})
	}
}

// standIn is a GitHub API that records each request, answers status when set,
// and creates check run 555 and reaction 777.
type standIn struct {
	mu       sync.Mutex
	requests []string
	bodies   []map[string]any
	status   int
	// checks are the check runs on the commit, by App id.
	checks map[string]string
}

func (s *standIn) serve(t *testing.T) integrations.Writer {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		var doc map[string]any
		_ = json.Unmarshal(body, &doc)
		s.requests = append(s.requests, r.Method+" "+r.URL.Path)
		s.bodies = append(s.bodies, doc)
		switch {
		case s.status != 0:
			w.WriteHeader(s.status)
		case r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `{"check_runs": [`+s.checks[r.URL.Query().Get("app_id")]+`]}`)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/check-runs"):
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"id": 555}`)
		case r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"id": 777}`)
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			_, _ = io.WriteString(w, `{}`)
		}
	}))
	t.Cleanup(srv.Close)
	// The address-checked client refuses loopback; the test reaches its server directly.
	previous := newClient
	t.Cleanup(func() { newClient = previous })
	newClient = func(baseURL, _ string, _ map[string]string, logger logging.Logger) *ghclient.Client {
		return ghclient.NewClient(baseURL, logger)
	}
	return integrations.Writer{Token: "tok", APIURL: srv.URL, Product: "Example Agents", Logger: logging.NewLoggerWithOutput(io.Discard)}
}

// Each origin asks for only the permission its writes need.
func TestPermissions(t *testing.T) {
	for _, tc := range []struct {
		fields map[string]string
		want   string
	}{
		{map[string]string{"head_sha": "abc123"}, "checks"},
		{map[string]string{"on": ghclient.ReactionOnIssue}, "issues"},
		{map[string]string{"on": ghclient.ReactionOnIssueComment}, "issues"},
		{map[string]string{"on": ghclient.ReactionOnReviewComment}, "pull_requests"},
	} {
		got := definition{}.Permissions(integrations.Origin{Fields: tc.fields})
		if len(got) != 1 || got[tc.want] != "write" || FeedbackPermissions[tc.want] != "write" {
			t.Errorf("Permissions(%v) = %v, want %s: write", tc.fields, got, tc.want)
		}
	}
}

func (s *standIn) take() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.requests
	s.requests, s.bodies = nil, nil
	return out
}

func checkOrigin(id string, superseded bool) integrations.Origin {
	return integrations.Origin{
		ID: id, Superseded: superseded, Fields: map[string]string{"repository": "example-org/api", "head_sha": "abc123", "id": "7"},
	}
}

const (
	listChecks = "GET /repos/example-org/api/commits/abc123/check-runs"
	postCheck  = "POST /repos/example-org/api/check-runs"
)

func checkWriter(w integrations.Writer) integrations.Writer {
	w.Author = "42"
	return w
}

// A check run is created, then updated by its kept id only when it changed. A
// lost create is found among kora's App's check runs, never another App's.
func TestRenderChecks_CreateThenUpdate(t *testing.T) {
	s := &standIn{}
	w := checkWriter(s.serve(t))
	runs := []integrations.RunView{run("r1", "rev", integrations.PhaseQueued, ""), run("r2", "triage", integrations.PhaseWorking, integrations.OutcomeSuccess)}
	state, err := definition{}.Render(context.Background(), w, checkOrigin("d1", false), runs)
	if err != nil || state["check/rev"] != "555" || state["check/triage"] != "555" {
		t.Fatalf("Render = %v, %v", state, err)
	}
	if got := s.take(); strings.Join(got, ",") != strings.Join([]string{listChecks, postCheck, listChecks, postCheck}, ",") {
		t.Errorf("requests = %v, want a lookup and a create per agent", got)
	}
	origin := checkOrigin("d1", false)
	origin.State = state
	runs[0].Phase, runs[0].Outcome = integrations.PhaseEnded, integrations.OutcomeSuccess
	if state, err = (definition{}).Render(context.Background(), w, origin, runs); err != nil || !strings.HasPrefix(state["sent/rev"], "completed|") {
		t.Fatalf("Render = %v, %v", state, err)
	}
	if got := s.take(); strings.Join(got, ",") != "PATCH /repos/example-org/api/check-runs/555" {
		t.Errorf("requests = %v, want the changed check run updated by id and the unchanged one left", got)
	}
	origin.State = state
	if _, err = (definition{}).Render(context.Background(), w, origin, runs); err != nil || len(s.take()) != 0 {
		t.Errorf("an unchanged render wrote again: %v", err)
	}

	s.checks = map[string]string{
		"42":  `{"id": 654, "external_id": "d1/r1"}`,
		"999": `{"id": 321, "external_id": "d2/r9"}`,
	}
	foreign := checkOrigin("d2", false)
	if _, err := (definition{}).Render(context.Background(), w, foreign, runs[:1]); err != nil {
		t.Fatal(err)
	}
	if got := s.take(); strings.Join(got, ",") != listChecks+","+postCheck {
		t.Errorf("requests = %v, want another App's check run ignored and one created", got)
	}
	if _, err := (definition{}).Render(context.Background(), w, checkOrigin("d1", false), runs[:1]); err != nil {
		t.Fatal(err)
	}
	if got := s.take(); strings.Join(got, ",") != listChecks+",PATCH /repos/example-org/api/check-runs/654" {
		t.Errorf("requests = %v, want kora's lost check run found and updated", got)
	}
}

// A superseded origin skips its open check runs once, leaves a completed one, then writes nothing.
func TestRenderChecks_Superseded(t *testing.T) {
	s := &standIn{}
	w := checkWriter(s.serve(t))
	runs := []integrations.RunView{run("r1", "rev", integrations.PhaseWorking, integrations.OutcomeSuccess), run("r2", "triage", integrations.PhaseEnded, integrations.OutcomeSuccess)}
	origin := checkOrigin("d1", true)
	origin.State = integrations.State{"check/rev": "11", "check/triage": "12", "sent/triage": "completed|success|d1/r2|Succeeded"}
	state, err := definition{}.Render(context.Background(), w, origin, runs)
	if err != nil || state["superseded"] == "" {
		t.Fatalf("Render = %v, %v", state, err)
	}
	if got := s.take(); strings.Join(got, ",") != "PATCH /repos/example-org/api/check-runs/11" {
		t.Fatalf("requests = %v, want only the open check run skipped", got)
	}
	origin.State = state
	if _, err := (definition{}).Render(context.Background(), w, origin, runs); err != nil || len(s.take()) != 0 {
		t.Errorf("a superseded origin wrote again: %v", err)
	}
	if supersededCheck.Conclusion != "skipped" || supersededCheck.Status != "completed" {
		t.Errorf("superseded check = %+v", supersededCheck)
	}
}

// A run that goes idle keeps its check run in progress, and the check run
// completes only when the run ends.
func TestRenderChecks_CompleteAtRunEnd(t *testing.T) {
	s := &standIn{}
	w := checkWriter(s.serve(t))
	origin := checkOrigin("d1", false)
	for _, step := range []struct {
		phase              integrations.Phase
		outcome            integrations.Outcome
		status, conclusion string
	}{
		{integrations.PhaseWorking, integrations.OutcomeSuccess, "in_progress", ""},
		{integrations.PhaseWaiting, integrations.OutcomeSuccess, "in_progress", ""},
		{integrations.PhaseWorking, integrations.OutcomeSuccess, "in_progress", ""},
		{integrations.PhaseWaiting, integrations.OutcomeFailure, "in_progress", ""},
		{integrations.PhaseEnded, integrations.OutcomeFailure, "completed", "failure"},
	} {
		state, err := definition{}.Render(context.Background(), w, origin, []integrations.RunView{run("r1", "rev", step.phase, step.outcome)})
		if err != nil {
			t.Fatal(err)
		}
		origin.State = state
		s.mu.Lock()
		body := s.bodies[len(s.bodies)-1]
		s.mu.Unlock()
		if body["status"] != step.status || (body["conclusion"] != nil && body["conclusion"] != step.conclusion) {
			t.Errorf("%s/%s wrote %v, want %s %s", step.phase, step.outcome, body, step.status, step.conclusion)
		}
		s.take()
	}
}

// A check origin writes check runs only for the runs its delivery started. A
// run it joined already has a check run from the delivery that started it.
func TestRenderChecks_JoinedRunGetsNoCheck(t *testing.T) {
	s := &standIn{}
	w := checkWriter(s.serve(t))
	joined := run("r1", "rev", integrations.PhaseWorking, integrations.OutcomeSuccess)
	joined.Started = false
	state, err := definition{}.Render(context.Background(), w, checkOrigin("d2", false), []integrations.RunView{joined})
	if err != nil || len(state) != 0 {
		t.Fatalf("Render = %v, %v", state, err)
	}
	if got := s.take(); len(got) != 0 {
		t.Errorf("requests = %v, want no check run for a joined run", got)
	}
}

// The GitHub reaction keeps eyes while a run works or waits, shows confused
// once a turn failed, and rocket once every run ended well.
func TestReactionContent(t *testing.T) {
	for _, tc := range []struct {
		runs []integrations.RunView
		want string
	}{
		{[]integrations.RunView{run("r1", "rev", integrations.PhaseQueued, "")}, "eyes"},
		{[]integrations.RunView{run("r1", "rev", integrations.PhaseWorking, integrations.OutcomeSuccess)}, "eyes"},
		{[]integrations.RunView{run("r1", "rev", integrations.PhaseWaiting, integrations.OutcomeSuccess)}, "eyes"},
		{[]integrations.RunView{run("r1", "rev", integrations.PhaseWaiting, integrations.OutcomeFailure)}, "confused"},
		{[]integrations.RunView{run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeFailure)}, "confused"},
		{[]integrations.RunView{run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeActionRequired)}, "confused"},
		{[]integrations.RunView{run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeSuccess)}, "rocket"},
	} {
		if got := reactions[integrations.Reaction(tc.runs)]; got != tc.want {
			t.Errorf("reaction for %s/%s = %s, want %s", tc.runs[0].Phase, tc.runs[0].Outcome, got, tc.want)
		}
	}
}

// A check_run or check_suite event is kora's when its App id is the
// integration's. Author is the App id.
func TestAuthored(t *testing.T) {
	if got := (definition{}).Author(integrations.Spec{GitHub: &integrations.GitHubSpec{AppID: "42"}}); got != "42" {
		t.Errorf("Author = %q", got)
	}
	tests := []struct {
		event, body string
		want        bool
	}{
		{"check_run", `{"check_run": {"app": {"id": 42}}}`, true},
		{"check_suite", `{"check_suite": {"app": {"id": 42}}}`, true},
		{"check_run", `{"check_run": {"app": {"id": 7}}}`, false},
		{"pull_request", `{"check_run": {"app": {"id": 42}}}`, false},
	}
	for _, tt := range tests {
		if got := (definition{}).Authored(tt.event, decodeBody([]byte(tt.body)), "42"); got != tt.want {
			t.Errorf("Authored(%s, %s) = %v, want %v", tt.event, tt.body, got, tt.want)
		}
	}
	if (definition{}).Authored("check_run", decodeBody([]byte(`{"check_run": {"app": {"id": 42}}}`)), "") {
		t.Error("an integration with no App id authored an event")
	}
}

// A create whose answer was lost leaves its reaction behind. The next render
// adds the new reaction and removes the App's stray one, and no one else's.
func TestRenderReactionRemovesAStray(t *testing.T) {
	var requests []string
	lost := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.Path)
		switch {
		case r.Method == http.MethodPost && lost:
			lost = false
			w.WriteHeader(http.StatusBadGateway)
		case r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"id": 778, "content": "confused", "user": {"id": 9}}`)
		case r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `[{"id": 777, "content": "eyes", "user": {"id": 9}}, {"id": 778, "content": "confused", "user": {"id": 9}},
				{"id": 5, "content": "eyes", "user": {"id": 1}}]`)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(srv.Close)
	previous := newClient
	t.Cleanup(func() { newClient = previous })
	newClient = func(baseURL, _ string, _ map[string]string, logger logging.Logger) *ghclient.Client {
		return ghclient.NewClient(baseURL, logger)
	}
	w := integrations.Writer{Token: "tok", APIURL: srv.URL, Logger: logging.NewLoggerWithOutput(io.Discard)}
	origin := integrations.Origin{ID: "d1", Fields: map[string]string{"repository": "example-org/api", "on": ghclient.ReactionOnIssueComment, "id": "1001"}}

	state, err := definition{}.Render(context.Background(), w, origin, []integrations.RunView{run("r1", "rev", integrations.PhaseWorking, integrations.OutcomeSuccess)})
	if err == nil || state["reaction_pending"] == "" {
		t.Fatalf("Render = %v, %v, want a pending reaction after the lost answer", state, err)
	}
	origin.State = state
	state, err = definition{}.Render(context.Background(), w, origin, []integrations.RunView{run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeFailure)})
	path := "/repos/example-org/api/issues/comments/1001/reactions"
	want := []string{"POST " + path, "POST " + path, "GET " + path, "DELETE " + path + "/777"}
	if err != nil || state["reaction"] != "778" || state["reaction_pending"] != "" || strings.Join(requests, ",") != strings.Join(want, ",") {
		t.Errorf("Render = %v, %v, requests %v, want the stray 777 removed", state, err, requests)
	}
}

// Stop and Re-run on a check run name the delivery and run of its external id.
func TestInteraction(t *testing.T) {
	body := func(action, identifier, externalID string) string {
		return `{"action":"` + action + `","requested_action":{"identifier":"` + identifier + `"},"check_run":{"id":555,"external_id":"` + externalID + `"}}`
	}
	tests := []struct {
		name, event, body string
		want              *integrations.Interaction
	}{
		{"stop", "check_run", body("requested_action", "stop", "d1/r1"), &integrations.Interaction{DeliveryID: "d1", RunID: "r1", Kind: integrations.InteractionStop}},
		{"re-run", "check_run", body("rerequested", "", "d1/r1"), &integrations.Interaction{DeliveryID: "d1", RunID: "r1", Kind: integrations.InteractionRerun}},
		{"another button", "check_run", body("requested_action", "fix", "d1/r1"), nil},
		{"a completed check run", "check_run", body("completed", "", "d1/r1"), nil},
		{"an external id with no run", "check_run", body("rerequested", "", "d1"), nil},
		{"a check suite", "check_suite", body("rerequested", "", "d1/r1"), nil},
	}
	for _, tt := range tests {
		got, ok := definition{}.Interaction(tt.event, decodeBody([]byte(tt.body)))
		if ok != (tt.want != nil) || (ok && got != *tt.want) {
			t.Errorf("%s: Interaction = %+v, %v, want %+v", tt.name, got, ok, tt.want)
		}
	}
}

// One reaction shows every run. A changed state removes the reaction kora
// added and adds the new one. The same state writes nothing.
func TestRenderReaction(t *testing.T) {
	s := &standIn{}
	w := s.serve(t)
	origin := integrations.Origin{ID: "d1", Fields: map[string]string{
		"repository": "example-org/api", "on": "/issues/comments/{id}/reactions", "id": "1001",
	}}
	working := []integrations.RunView{run("r1", "rev", integrations.PhaseWorking, integrations.OutcomeSuccess)}
	state, err := definition{}.Render(context.Background(), w, origin, working)
	if err != nil || state["reaction"] != "777" || state["reaction_content"] != "eyes" {
		t.Fatalf("Render = %v, %v", state, err)
	}
	origin.State = state
	if _, err := (definition{}).Render(context.Background(), w, origin, working); err != nil || len(s.take()) != 1 {
		t.Fatalf("the same reaction wrote again: %v", err)
	}

	// A failed run wins over a waiting one.
	done := []integrations.RunView{
		run("r1", "rev", integrations.PhaseWaiting, integrations.OutcomeSuccess), run("r2", "triage", integrations.PhaseEnded, integrations.OutcomeFailure),
	}
	state, err = definition{}.Render(context.Background(), w, origin, done)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"DELETE /repos/example-org/api/issues/comments/1001/reactions/777",
		"POST /repos/example-org/api/issues/comments/1001/reactions",
	}
	if got := s.take(); strings.Join(got, ",") != strings.Join(want, ",") || state["reaction_content"] != "confused" {
		t.Errorf("requests = %v, state %v, want the reaction replaced with confused", got, state)
	}
}

func TestRenderErrorClasses(t *testing.T) {
	tests := []struct {
		status int
		want   error
	}{
		{http.StatusInternalServerError, integrations.ErrFeedbackUnavailable},
		{http.StatusTooManyRequests, integrations.ErrFeedbackUnavailable},
		{http.StatusForbidden, integrations.ErrFeedbackRefused},
		{http.StatusNotFound, integrations.ErrFeedbackRefused},
		{http.StatusUnprocessableEntity, integrations.ErrFeedbackRefused},
	}
	for _, tt := range tests {
		s := &standIn{status: tt.status}
		w := s.serve(t)
		_, err := definition{}.Render(context.Background(), w, checkOrigin("d1", false), []integrations.RunView{run("r1", "rev", integrations.PhaseQueued, "")})
		if !errors.Is(err, tt.want) {
			t.Errorf("status %d: err = %v, want %v", tt.status, err, tt.want)
		}
	}
}
