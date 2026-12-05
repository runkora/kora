package slack

import (
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

func TestFeedbackOrigin(t *testing.T) {
	tests := []struct {
		name, event, body string
		want              *integrations.Origin
	}{
		{"mention", "mention", `{"team_id":"T1","event":{"type":"app_mention","user":"U1","channel":"C1","ts":"1.1"}}`, &integrations.Origin{
			Kind: integrations.OriginReaction, Subject: "T1/C1/1.1", Fields: map[string]string{"channel": "C1", "ts": "1.1", "thread_ts": "", "sender": "U1"}, Thread: "T1/C1/1.1",
		}},
		{"a reply in a thread is its own origin", "mention", `{"team_id":"T1","event":{"type":"app_mention","user":"U1","channel":"C1","ts":"1.2","thread_ts":"1.1"}}`, &integrations.Origin{
			Kind: integrations.OriginReaction, Subject: "T1/C1/1.2", Fields: map[string]string{"channel": "C1", "ts": "1.2", "thread_ts": "1.1", "sender": "U1"}, Thread: "T1/C1/1.1",
		}},
		{"direct message", "direct_message", `{"team_id":"T1","event":{"type":"message","channel_type":"im","user":"U2","channel":"D1","ts":"2.1"}}`, &integrations.Origin{
			Kind: integrations.OriginReaction, Subject: "T1/D1/2.1", Fields: map[string]string{"channel": "D1", "ts": "2.1", "thread_ts": "", "sender": "U2"}, Thread: "T1/D1/2.1",
		}},
		{"another event", "", `{"team_id":"T1","event":{"type":"message","bot_id":"B1","channel":"C1","ts":"1.1"}}`, nil},
		{"no sender", "mention", `{"team_id":"T1","event":{"type":"app_mention","channel":"C1","ts":"1.1"}}`, nil},
		{"no ts", "mention", `{"team_id":"T1","event":{"type":"app_mention","user":"U1","channel":"C1"}}`, nil},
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
			if !ok || got.Kind != tt.want.Kind || got.Subject != tt.want.Subject || got.Thread != tt.want.Thread || !maps.Equal(got.Fields, tt.want.Fields) {
				t.Errorf("Origin = %+v, %v, want %+v", got, ok, *tt.want)
			}
		})
	}
}

func run(id string, phase integrations.Phase, outcome integrations.Outcome) integrations.RunState {
	return integrations.RunState{RunID: id, Agent: "helper", URL: "https://console.example/agents/helper/runs/" + id, Phase: phase, Outcome: outcome}
}

func TestReactions(t *testing.T) {
	working := run("r1", integrations.PhaseWorking, integrations.OutcomeSuccess)
	waiting := run("r2", integrations.PhaseWaiting, integrations.OutcomeSuccess)
	failed := run("r3", integrations.PhaseEnded, integrations.OutcomeFailure)
	budget := run("r4", integrations.PhaseEnded, integrations.OutcomeActionRequired)
	done := run("r5", integrations.PhaseEnded, integrations.OutcomeSuccess)
	cancelled := run("r6", integrations.PhaseEnded, integrations.OutcomeCancelled)
	tests := []struct {
		name string
		runs []integrations.RunState
		want string
	}{
		{"working wins", []integrations.RunState{failed, waiting, working}, "eyes"},
		{"queued is working", []integrations.RunState{run("r0", integrations.PhaseQueued, ""), done}, "eyes"},
		{"failed before waiting", []integrations.RunState{failed, waiting}, "x"},
		{"a waiting run whose turn errored is failed", []integrations.RunState{run("r7", integrations.PhaseWaiting, integrations.OutcomeFailure), done}, "x"},
		{"waiting", []integrations.RunState{waiting, done}, "hourglass_flowing_sand"},
		{"failed wins over success", []integrations.RunState{done, failed}, "x"},
		{"budget exhausted is failed", []integrations.RunState{budget}, "x"},
		{"succeeded", []integrations.RunState{done, cancelled}, "white_check_mark"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := reactions[integrations.Reaction(tt.runs)]; got != tt.want {
				t.Errorf("reaction = %q, want %q", got, tt.want)
			}
		})
	}
}

// standIn is a Slack Web API that records each call and answers with the
// method's entry in answers, answer, or status when set.
type standIn struct {
	mu      sync.Mutex
	calls   []string
	forms   []url.Values
	answers map[string]string
	answer  string
	status  int
	header  http.Header
}

func (s *standIn) serve(t *testing.T) integrations.Writer {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		_ = r.ParseForm()
		method := strings.TrimPrefix(r.URL.Path, "/api/")
		s.calls = append(s.calls, method+" "+r.PostForm.Get("name"))
		s.forms = append(s.forms, r.PostForm)
		maps.Copy(w.Header(), s.header)
		if s.status != 0 {
			w.WriteHeader(s.status)
			return
		}
		answer, ok := s.answers[method]
		if !ok {
			answer = s.answer
		}
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	return integrations.Writer{Token: "xoxb-bot", APIURL: srv.URL + "/api", Client: srv.Client(), Product: "Example Agents", Logger: logging.NewLoggerWithOutput(io.Discard)}
}

func messageOrigin(thread string) integrations.Origin {
	return integrations.Origin{ID: "o1", Kind: integrations.OriginReaction, Subject: "T1/C1/1.2",
		Fields: map[string]string{"channel": "C1", "ts": "1.2", "thread_ts": thread, "sender": "U1"}}
}

// The reaction follows the runs from working to waiting, back to working on
// resume, and to the end, and the sender gets the link of each run once.
func TestReport(t *testing.T) {
	s := &standIn{answer: `{"ok":true,"message_ts":"9.9"}`}
	w := s.serve(t)
	report := func(origin integrations.Origin, runs ...integrations.RunState) integrations.Origin {
		t.Helper()
		got, err := definition{}.Report(context.Background(), w, origin, integrations.OriginState{Runs: runs})
		if err != nil {
			t.Fatalf("Report: %v", err)
		}
		return got
	}

	o := report(messageOrigin("1.1"), run("r1", integrations.PhaseWorking, integrations.OutcomeSuccess), run("r2", integrations.PhaseQueued, ""))
	o = report(o, run("r1", integrations.PhaseWorking, integrations.OutcomeSuccess), run("r2", integrations.PhaseWorking, integrations.OutcomeSuccess))
	o = report(o, run("r1", integrations.PhaseWaiting, integrations.OutcomeSuccess), run("r2", integrations.PhaseWaiting, integrations.OutcomeSuccess))
	o = report(o, run("r1", integrations.PhaseWorking, integrations.OutcomeSuccess), run("r2", integrations.PhaseWaiting, integrations.OutcomeSuccess))
	o = report(o, run("r1", integrations.PhaseEnded, integrations.OutcomeSuccess), run("r2", integrations.PhaseEnded, integrations.OutcomeCancelled))

	want := []string{
		"reactions.add eyes", "chat.postEphemeral ",
		"chat.postEphemeral ",
		"reactions.remove eyes", "reactions.add hourglass_flowing_sand",
		"reactions.remove hourglass_flowing_sand", "reactions.add eyes",
		"reactions.remove eyes", "reactions.add white_check_mark",
	}
	if strings.Join(s.calls, ",") != strings.Join(want, ",") {
		t.Fatalf("calls = %q, want %q", s.calls, want)
	}
	first, second := s.forms[1], s.forms[2]
	if first.Get("user") != "U1" || first.Get("channel") != "C1" || first.Get("thread_ts") != "1.1" ||
		first.Get("text") != "Follow the <https://console.example/agents/helper/runs/r1|helper run> in Example Agents." {
		t.Errorf("first message = %v", first)
	}
	if !strings.Contains(second.Get("text"), "runs/r2|") || strings.Contains(second.Get("text"), "runs/r1|") {
		t.Errorf("second message = %q, want only the run that started since", second.Get("text"))
	}
	if o.Created["reaction"] != "white_check_mark" || o.Created["message/r1"] != "9.9" || o.Created["message/r2"] != "9.9" {
		t.Errorf("Created = %v", o.Created)
	}
}

// A top-level message is its own thread, and a reaction Slack already has or
// already lost is no failure.
func TestReportTopLevelAndIdempotent(t *testing.T) {
	s := &standIn{answer: `{"ok":true}`, answers: map[string]string{
		"reactions.remove": `{"ok":false,"error":"no_reaction"}`, "reactions.add": `{"ok":false,"error":"already_reacted"}`,
	}}
	origin := messageOrigin("")
	origin.Created = map[string]string{"reaction": "eyes", "message/r1": "9.9"}
	got, err := definition{}.Report(context.Background(), s.serve(t), origin, integrations.OriginState{Runs: []integrations.RunState{
		run("r1", integrations.PhaseEnded, integrations.OutcomeFailure), run("r2", integrations.PhaseEnded, integrations.OutcomeSuccess),
	}})
	if err != nil || got.Created["reaction"] != "x" || got.Created["message/r2"] != "sent" {
		t.Fatalf("Report = %v, %v", got.Created, err)
	}
	if len(s.forms) != 3 || s.forms[2].Get("thread_ts") != "1.2" || !strings.Contains(s.forms[2].Get("text"), "runs/r2|") ||
		strings.Contains(s.forms[2].Get("text"), "runs/r1|") {
		t.Errorf("calls = %v, last form %v, want only r2's link in the message's own thread", s.calls, s.forms[len(s.forms)-1])
	}
}

func TestReportErrorClasses(t *testing.T) {
	tests := []struct {
		name   string
		status int
		answer string
		header http.Header
		want   error
	}{
		{"a 5xx", http.StatusInternalServerError, "", nil, integrations.ErrFeedbackUnavailable},
		{"internal_error", 0, `{"ok":false,"error":"internal_error"}`, nil, integrations.ErrFeedbackUnavailable},
		{"a 429", http.StatusTooManyRequests, "", http.Header{"Retry-After": {"30"}}, integrations.ErrFeedbackRateLimited},
		{"missing_scope", 0, `{"ok":false,"error":"missing_scope"}`, nil, integrations.ErrFeedbackForbidden},
		{"message_not_found", 0, `{"ok":false,"error":"message_not_found"}`, nil, integrations.ErrFeedbackNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &standIn{status: tt.status, answer: tt.answer, header: tt.header}
			_, err := definition{}.Report(context.Background(), s.serve(t), messageOrigin(""),
				integrations.OriginState{Runs: []integrations.RunState{run("r1", integrations.PhaseWorking, integrations.OutcomeSuccess)}})
			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
			var ra *integrations.RetryAfterError
			if tt.header != nil && (!errors.As(err, &ra) || ra.After.Seconds() != 30) {
				t.Errorf("err = %v, want a 30s Retry-After", err)
			}
		})
	}
	// Any other refusal is in no class, so the writer does not retry it.
	s := &standIn{answer: `{"ok":false,"error":"invalid_name"}`}
	_, err := definition{}.Report(context.Background(), s.serve(t), messageOrigin(""),
		integrations.OriginState{Runs: []integrations.RunState{run("r1", integrations.PhaseWorking, integrations.OutcomeSuccess)}})
	for _, class := range []error{integrations.ErrFeedbackUnavailable, integrations.ErrFeedbackRateLimited, integrations.ErrFeedbackForbidden, integrations.ErrFeedbackNotFound} {
		if errors.Is(err, class) {
			t.Errorf("err = %v, want no class", err)
		}
	}
}

func TestPermissionsAreNone(t *testing.T) {
	if p := (definition{}).Permissions(); p != nil {
		t.Errorf("Permissions = %v, want nil", p)
	}
}

// A failed message keeps the reaction it wrote and fails as a message.
func TestReportMessageFails(t *testing.T) {
	s := &standIn{answer: `{"ok":true}`, answers: map[string]string{"chat.postEphemeral": `{"ok":false,"error":"user_not_in_channel"}`}}
	got, err := definition{}.Report(context.Background(), s.serve(t), messageOrigin(""),
		integrations.OriginState{Runs: []integrations.RunState{run("r1", integrations.PhaseWorking, integrations.OutcomeSuccess)}})
	if !errors.As(err, new(*integrations.MessageError)) || !errors.Is(err, integrations.ErrFeedbackNotFound) {
		t.Errorf("err = %v, want a not found message error", err)
	}
	if got.Created["reaction"] != "eyes" || got.Created["message/r1"] != "" {
		t.Errorf("Created = %v, want the reaction and no message", got.Created)
	}
}

// A network failure is a provider outage the writer retries.
func TestReportNetworkFailure(t *testing.T) {
	w := (&standIn{}).serve(t)
	w.APIURL = "http://127.0.0.1:1/api"
	_, err := definition{}.Report(context.Background(), w, messageOrigin(""),
		integrations.OriginState{Runs: []integrations.RunState{run("r1", integrations.PhaseWorking, integrations.OutcomeSuccess)}})
	if !errors.Is(err, integrations.ErrFeedbackUnavailable) {
		t.Errorf("err = %v, want ErrFeedbackUnavailable", err)
	}
}
