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

func TestCommitStatus(t *testing.T) {
	tests := []struct {
		name               string
		runs               []integrations.RunView
		state, description string
		target             string
	}{
		{"queued", []integrations.RunView{run("r1", "rev", integrations.PhaseQueued, "")}, "pending", "Queued", "r1"},
		{"working", []integrations.RunView{run("r1", "rev", integrations.PhaseWorking, integrations.OutcomeSuccess)}, "pending", "Working", "r1"},
		{"waiting", []integrations.RunView{run("r1", "rev", integrations.PhaseWaiting, integrations.OutcomeSuccess)}, "pending", "Waiting in Example Agents", "r1"},
		{"waiting after a failed turn", []integrations.RunView{run("r1", "rev", integrations.PhaseWaiting, integrations.OutcomeFailure)}, "pending", "Waiting in Example Agents", "r1"},
		{"waiting after a guardrail pause", []integrations.RunView{run("r1", "rev", integrations.PhaseWaiting, integrations.OutcomeActionRequired)}, "pending", "Waiting in Example Agents", "r1"},
		{"succeeded", []integrations.RunView{run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeSuccess)}, "success", "Succeeded", "r1"},
		{"failed, or ended after a failed turn", []integrations.RunView{run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeFailure)}, "failure", "Failed", "r1"},
		{"budget or guardrail", []integrations.RunView{run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeActionRequired)}, "error", "Needs attention", "r1"},
		{"terminated", []integrations.RunView{run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeCancelled)}, "error", "Stopped", "r1"},
		{"terminated beside a success", []integrations.RunView{
			run("r1", "rev", integrations.PhaseEnded, integrations.OutcomeCancelled), run("r2", "rev", integrations.PhaseEnded, integrations.OutcomeSuccess),
		}, "success", "Succeeded", "r2"},
		{"one run waiting beside a newer ended run", []integrations.RunView{
			run("r1", "rev", integrations.PhaseWaiting, integrations.OutcomeSuccess), run("r2", "rev", integrations.PhaseEnded, integrations.OutcomeSuccess),
		}, "pending", "Waiting in Example Agents", "r1"},
		{"one run still working", []integrations.RunView{
			run("r1", "rev", integrations.PhaseWorking, integrations.OutcomeSuccess), run("r2", "rev", integrations.PhaseEnded, integrations.OutcomeFailure),
		}, "pending", "Working", "r1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := commitStatus("Example Agents", tt.runs)
			if got.State != tt.state || got.Description != tt.description || !strings.HasSuffix(got.TargetURL, "/runs/"+tt.target) {
				t.Errorf("commitStatus = %+v, want %s %q linked to %s", got, tt.state, tt.description, tt.target)
			}
		})
	}
}

// standIn is a GitHub API that records each request, answers status when set,
// and creates reaction 777.
type standIn struct {
	mu       sync.Mutex
	requests []string
	bodies   []map[string]any
	status   int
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

// Each origin asks for only what its writes need. An issue comment may be on a
// pull request, so it asks for pull_requests: write as well as issues: write.
func TestPermissions(t *testing.T) {
	for _, tc := range []struct {
		fields map[string]string
		want   map[string]string
	}{
		{map[string]string{"head_sha": "abc123"}, map[string]string{"statuses": "write"}},
		{map[string]string{"on": ghclient.ReactionOnIssue}, map[string]string{"issues": "write"}},
		{map[string]string{"on": ghclient.ReactionOnIssueComment}, map[string]string{"issues": "write", "pull_requests": "write"}},
		{map[string]string{"on": ghclient.ReactionOnReviewComment}, map[string]string{"pull_requests": "write"}},
	} {
		got := definition{}.Permissions(integrations.Origin{Fields: tc.fields})
		if !maps.Equal(got, tc.want) {
			t.Errorf("Permissions(%v) = %v, want %v", tc.fields, got, tc.want)
		}
		for name, level := range got {
			if FeedbackPermissions[name] != level {
				t.Errorf("Permissions(%v) asks for %s: %s outside FeedbackPermissions", tc.fields, name, level)
			}
		}
	}
}

// A refused write carries the status GitHub answered with; a lost connection carries none.
func TestProviderStatus_OfRefusedWrite(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusUnprocessableEntity, http.StatusBadGateway} {
		s := &standIn{status: status}
		w := s.serve(t)
		origin := integrations.Origin{Fields: map[string]string{"repository": "example-org/api", "on": ghclient.ReactionOnIssueComment, "id": "9"}}
		_, err := definition{}.Render(context.Background(), w, origin, []integrations.RunView{run("r1", "rev", integrations.PhaseWorking, integrations.OutcomeSuccess)})
		if err == nil || integrations.ProviderStatus(err) != status {
			t.Errorf("status %d: err = %v, ProviderStatus = %d", status, err, integrations.ProviderStatus(err))
		}
	}
	if got := integrations.ProviderStatus(feedbackError(errors.New("connection reset"))); got != 0 {
		t.Errorf("ProviderStatus of a network error = %d, want 0", got)
	}
}

func (s *standIn) take() ([]string, []map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	requests, bodies := s.requests, s.bodies
	s.requests, s.bodies = nil, nil
	return requests, bodies
}

func statusOrigin(superseded bool) integrations.Origin {
	return integrations.Origin{
		Superseded: superseded, Fields: map[string]string{"repository": "example-org/api", "head_sha": "abc123", "id": "7"},
	}
}

const postStatus = "POST /repos/example-org/api/statuses/abc123"

// Each agent gets one status, named by the product and the agent and linked to
// the run. A render writes only the statuses that changed.
func TestRenderStatuses_WritesOnlyChanges(t *testing.T) {
	s := &standIn{}
	w := s.serve(t)
	runs := []integrations.RunView{run("r1", "rev", integrations.PhaseQueued, ""), run("r2", "triage", integrations.PhaseWorking, integrations.OutcomeSuccess)}
	origin := statusOrigin(false)
	state, err := definition{}.Render(context.Background(), w, origin, runs)
	if err != nil {
		t.Fatal(err)
	}
	requests, bodies := s.take()
	if strings.Join(requests, ",") != postStatus+","+postStatus || bodies[0]["context"] != "Example Agents / rev" ||
		bodies[1]["target_url"] != runs[1].URL || bodies[1]["state"] != "pending" {
		t.Errorf("requests = %v, bodies %v, want a pending status per agent", requests, bodies)
	}
	origin.State = state
	runs[0].Phase, runs[0].Outcome = integrations.PhaseEnded, integrations.OutcomeSuccess
	if state, err = (definition{}).Render(context.Background(), w, origin, runs); err != nil {
		t.Fatal(err)
	}
	if requests, bodies = s.take(); len(requests) != 1 || bodies[0]["context"] != "Example Agents / rev" || bodies[0]["state"] != "success" {
		t.Errorf("requests = %v, bodies %v, want only the changed status written", requests, bodies)
	}
	origin.State = state
	if _, err = (definition{}).Render(context.Background(), w, origin, runs); err != nil {
		t.Fatal(err)
	}
	if requests, _ = s.take(); len(requests) != 0 {
		t.Errorf("an unchanged render wrote %v", requests)
	}
}

// A superseded origin marks its pending statuses once, leaves an ended one and
// an agent it never wrote, then writes nothing.
func TestRenderStatuses_Superseded(t *testing.T) {
	s := &standIn{}
	w := s.serve(t)
	runs := []integrations.RunView{
		run("r1", "rev", integrations.PhaseWorking, integrations.OutcomeSuccess), run("r2", "triage", integrations.PhaseEnded, integrations.OutcomeSuccess),
		run("r3", "docs", integrations.PhaseWorking, integrations.OutcomeSuccess),
	}
	origin := statusOrigin(true)
	origin.State = integrations.State{"sent/rev": "pending|Working", "sent/triage": "success|Succeeded"}
	state, err := definition{}.Render(context.Background(), w, origin, runs)
	if err != nil || state["superseded"] == "" {
		t.Fatalf("Render = %v, %v", state, err)
	}
	requests, bodies := s.take()
	if len(requests) != 1 || bodies[0]["context"] != "Example Agents / rev" || bodies[0]["state"] != "success" ||
		bodies[0]["description"] != "Superseded by a newer commit." {
		t.Fatalf("requests = %v, bodies %v, want only the pending status superseded", requests, bodies)
	}
	origin.State = state
	if _, err := (definition{}).Render(context.Background(), w, origin, runs); err != nil {
		t.Fatal(err)
	}
	if requests, _ = s.take(); len(requests) != 0 {
		t.Errorf("a superseded origin wrote again: %v", requests)
	}
}

// A run that goes idle keeps its status pending, and the status completes only
// when the run ends, with the outcome of a failed turn.
func TestRenderStatuses_CompleteAtRunEnd(t *testing.T) {
	s := &standIn{}
	w := s.serve(t)
	origin := statusOrigin(false)
	for _, step := range []struct {
		phase   integrations.Phase
		outcome integrations.Outcome
		want    string
	}{
		{integrations.PhaseWorking, integrations.OutcomeSuccess, "pending"},
		{integrations.PhaseWaiting, integrations.OutcomeSuccess, "pending"},
		{integrations.PhaseWorking, integrations.OutcomeSuccess, "pending"},
		{integrations.PhaseWaiting, integrations.OutcomeFailure, "pending"},
		{integrations.PhaseEnded, integrations.OutcomeFailure, "failure"},
	} {
		state, err := definition{}.Render(context.Background(), w, origin, []integrations.RunView{run("r1", "rev", step.phase, step.outcome)})
		if err != nil {
			t.Fatal(err)
		}
		origin.State = state
		if _, bodies := s.take(); len(bodies) == 0 || bodies[len(bodies)-1]["state"] != step.want {
			t.Errorf("%s/%s wrote %v, want %s", step.phase, step.outcome, bodies, step.want)
		}
	}
}

// A status origin writes statuses only for the runs its delivery started. A run
// it joined already has a status from the delivery that started it.
func TestRenderStatuses_JoinedRunGetsNone(t *testing.T) {
	s := &standIn{}
	w := s.serve(t)
	joined := run("r1", "rev", integrations.PhaseWorking, integrations.OutcomeSuccess)
	joined.Started = false
	state, err := definition{}.Render(context.Background(), w, statusOrigin(false), []integrations.RunView{joined})
	if err != nil || len(state) != 0 {
		t.Fatalf("Render = %v, %v", state, err)
	}
	if requests, _ := s.take(); len(requests) != 0 {
		t.Errorf("requests = %v, want no status for a joined run", requests)
	}
}

// A push that joins a run writes the run's status on its own new commit, pending
// and then the run's end, since no other delivery writes to that commit.
func TestRenderStatuses_JoinedPushGetsItsOwn(t *testing.T) {
	s := &standIn{}
	w := s.serve(t)
	push := statusOrigin(false)
	push.Replaces, push.Fields["head_sha"] = true, "def456"
	joined := run("r1", "rev", integrations.PhaseWorking, integrations.OutcomeSuccess)
	joined.Started = false
	for _, want := range []string{"pending", "success"} {
		state, err := definition{}.Render(context.Background(), w, push, []integrations.RunView{joined})
		if err != nil {
			t.Fatal(err)
		}
		push.State = state
		requests, bodies := s.take()
		if len(requests) != 1 || requests[0] != "POST /repos/example-org/api/statuses/def456" || bodies[0]["state"] != want {
			t.Errorf("requests = %v, bodies %v, want %s on the push's commit", requests, bodies, want)
		}
		joined.Phase = integrations.PhaseEnded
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
	origin := integrations.Origin{Fields: map[string]string{"repository": "example-org/api", "on": ghclient.ReactionOnIssueComment, "id": "1001"}}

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

// One reaction shows every run. A changed state removes the reaction kora
// added and adds the new one. The same state writes nothing.
func TestRenderReaction(t *testing.T) {
	s := &standIn{}
	w := s.serve(t)
	origin := integrations.Origin{Fields: map[string]string{
		"repository": "example-org/api", "on": "/issues/comments/{id}/reactions", "id": "1001",
	}}
	working := []integrations.RunView{run("r1", "rev", integrations.PhaseWorking, integrations.OutcomeSuccess)}
	state, err := definition{}.Render(context.Background(), w, origin, working)
	if err != nil || state["reaction"] != "777" || state["reaction_content"] != "eyes" {
		t.Fatalf("Render = %v, %v", state, err)
	}
	origin.State = state
	if _, err := (definition{}).Render(context.Background(), w, origin, working); err != nil {
		t.Fatal(err)
	}
	if requests, _ := s.take(); len(requests) != 1 {
		t.Fatalf("the same reaction wrote again: %v", requests)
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
	if got, _ := s.take(); strings.Join(got, ",") != strings.Join(want, ",") || state["reaction_content"] != "confused" {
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
		_, err := definition{}.Render(context.Background(), w, statusOrigin(false), []integrations.RunView{run("r1", "rev", integrations.PhaseQueued, "")})
		if !errors.Is(err, tt.want) {
			t.Errorf("status %d: err = %v, want %v", tt.status, err, tt.want)
		}
	}
}
