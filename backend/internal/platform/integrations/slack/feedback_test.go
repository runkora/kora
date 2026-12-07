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
	"time"

	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	slackclient "github.com/runkora/kora/backend/internal/platform/clients/slack"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

func TestFeedbackOrigin(t *testing.T) {
	tests := []struct {
		name, event, body string
		want              map[string]string
	}{
		{"mention", "mention", `{"event":{"type":"app_mention","user":"U1","channel":"C1","ts":"1.1"}}`,
			map[string]string{"channel": "C1", "ts": "1.1", "thread_ts": "1.1", "sender": "U1"}},
		{"a reply in a thread is its own origin", "mention", `{"event":{"type":"app_mention","user":"U1","channel":"C1","ts":"1.2","thread_ts":"1.1"}}`,
			map[string]string{"channel": "C1", "ts": "1.2", "thread_ts": "1.1", "sender": "U1"}},
		{"direct message", "direct_message", `{"event":{"type":"message","channel_type":"im","user":"U2","channel":"D1","ts":"2.1"}}`,
			map[string]string{"channel": "D1", "ts": "2.1", "thread_ts": "2.1", "sender": "U2"}},
		{"another event", "reaction_added", `{"event":{"type":"reaction_added","user":"U1","channel":"C1","ts":"1.1"}}`, nil},
		{"no sender", "mention", `{"event":{"type":"app_mention","channel":"C1","ts":"1.1"}}`, nil},
		{"no ts", "mention", `{"event":{"type":"app_mention","user":"U1","channel":"C1"}}`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := definition{}.Origin(tt.event, decodeBody([]byte(tt.body)))
			if ok != (tt.want != nil) || !maps.Equal(got.Fields, tt.want) {
				t.Errorf("Origin = %+v, %v, want fields %v", got, ok, tt.want)
			}
		})
	}
}

func run(id string, phase integrations.Phase, outcome integrations.Outcome) integrations.RunView {
	return integrations.RunView{RunID: id, Agent: "helper", URL: "https://console.example/agents/helper/runs/" + id, Phase: phase, Outcome: outcome, Started: true}
}

func TestReactions(t *testing.T) {
	working := run("r1", integrations.PhaseWorking, integrations.OutcomeSuccess)
	waiting := run("r2", integrations.PhaseWaiting, integrations.OutcomeSuccess)
	failed := run("r3", integrations.PhaseEnded, integrations.OutcomeFailure)
	done := run("r5", integrations.PhaseEnded, integrations.OutcomeSuccess)
	tests := []struct {
		name string
		runs []integrations.RunView
		want string
	}{
		{"working wins", []integrations.RunView{failed, waiting, working}, "eyes"},
		{"queued is working", []integrations.RunView{run("r0", integrations.PhaseQueued, ""), done}, "eyes"},
		{"failed wins over waiting", []integrations.RunView{failed, waiting}, "x"},
		{"a waiting run whose turn failed is failed", []integrations.RunView{run("r7", integrations.PhaseWaiting, integrations.OutcomeFailure), done}, "x"},
		{"budget exhausted is failed", []integrations.RunView{run("r4", integrations.PhaseEnded, integrations.OutcomeActionRequired)}, "x"},
		{"waiting", []integrations.RunView{waiting, done}, "hourglass_flowing_sand"},
		{"succeeded", []integrations.RunView{done, run("r6", integrations.PhaseEnded, integrations.OutcomeCancelled)}, "white_check_mark"},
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
// method's entry in answers, `{"ok":true}`, or status when set.
type standIn struct {
	mu      sync.Mutex
	calls   []string
	forms   []url.Values
	answers map[string]string
	status  int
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
		if s.status != 0 {
			w.WriteHeader(s.status)
			return
		}
		answer, ok := s.answers[method]
		if !ok {
			answer = `{"ok":true}`
		}
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(srv.Close)
	// The address-checked client refuses loopback; the test reaches its server directly.
	previous := newClient
	t.Cleanup(func() { newClient = previous })
	newClient = func(logger logging.Logger, _ string, _ map[string]string) *slackclient.Client {
		return slackclient.NewClientWith(httpclient.New("slack-test", logger, time.Second))
	}
	return integrations.Writer{Token: "xoxb-bot", APIURL: srv.URL + "/api", Product: "Example Agents", Logger: logging.NewLoggerWithOutput(io.Discard)}
}

func messageOrigin() integrations.Origin {
	return integrations.Origin{ID: "d1", Fields: map[string]string{"channel": "C1", "ts": "1.2", "thread_ts": "1.1", "sender": "U1"}}
}

// The reaction follows the runs, an unchanged render calls nothing, and the
// sender gets one link per started run past queued, none for a joined run.
func TestRender(t *testing.T) {
	s := &standIn{}
	w := s.serve(t)
	origin := messageOrigin()
	joined := run("j1", integrations.PhaseWorking, integrations.OutcomeSuccess)
	joined.Started = false
	render := func(runs ...integrations.RunView) {
		t.Helper()
		state, err := definition{}.Render(context.Background(), w, origin, runs)
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		origin.State = state
	}

	render(run("r1", integrations.PhaseWorking, integrations.OutcomeSuccess), run("r2", integrations.PhaseQueued, ""), joined)
	render(run("r1", integrations.PhaseWorking, integrations.OutcomeSuccess), run("r2", integrations.PhaseWorking, integrations.OutcomeSuccess), joined)
	render(run("r1", integrations.PhaseWaiting, integrations.OutcomeSuccess), run("r2", integrations.PhaseWaiting, integrations.OutcomeSuccess))
	render(run("r1", integrations.PhaseWorking, integrations.OutcomeSuccess), run("r2", integrations.PhaseWaiting, integrations.OutcomeSuccess))
	render(run("r1", integrations.PhaseEnded, integrations.OutcomeSuccess), run("r2", integrations.PhaseEnded, integrations.OutcomeSuccess))
	render(run("r1", integrations.PhaseEnded, integrations.OutcomeSuccess), run("r2", integrations.PhaseEnded, integrations.OutcomeSuccess))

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
		t.Errorf("first link = %v", first)
	}
	if !strings.Contains(second.Get("text"), "runs/r2|") {
		t.Errorf("second link = %q, want r2's", second.Get("text"))
	}
}

// A reaction Slack already has or already lost is no failure, and a link the
// state holds is not posted again.
func TestRenderIdempotent(t *testing.T) {
	s := &standIn{answers: map[string]string{
		"reactions.remove": `{"ok":false,"error":"no_reaction"}`, "reactions.add": `{"ok":false,"error":"already_reacted"}`,
	}}
	origin := messageOrigin()
	origin.State = integrations.State{"reaction": "eyes", "link/r1": "sent"}
	state, err := definition{}.Render(context.Background(), s.serve(t), origin, []integrations.RunView{run("r1", integrations.PhaseEnded, integrations.OutcomeFailure)})
	if err != nil || state["reaction"] != "x" || state["link/r1"] != "sent" {
		t.Fatalf("Render = %v, %v", state, err)
	}
	if want := "reactions.remove eyes,reactions.add x"; strings.Join(s.calls, ",") != want {
		t.Errorf("calls = %q, want %q", s.calls, want)
	}
}

// A failed add keeps no reaction but marks one pending. The next render adds its
// reaction and removes the bot's others, such as one whose add answer was lost.
func TestRenderSwapFailsPartWay(t *testing.T) {
	s := &standIn{answers: map[string]string{"reactions.add": `{"ok":false,"error":"internal_error"}`}}
	w := s.serve(t)
	origin := messageOrigin()
	origin.State = integrations.State{"reaction": "eyes"}
	state, err := definition{}.Render(context.Background(), w, origin, []integrations.RunView{run("r1", integrations.PhaseEnded, integrations.OutcomeSuccess)})
	if !errors.Is(err, integrations.ErrFeedbackUnavailable) || state["reaction"] != "" || state["reaction_pending"] == "" {
		t.Fatalf("Render = %v, %v, want a pending reaction and an outage", state, err)
	}
	s.mu.Lock()
	s.calls, s.answers = nil, nil
	s.mu.Unlock()
	origin.State = state
	state, err = definition{}.Render(context.Background(), w, origin, []integrations.RunView{run("r1", integrations.PhaseEnded, integrations.OutcomeFailure)})
	want := "reactions.add x,reactions.remove eyes,reactions.remove hourglass_flowing_sand,reactions.remove white_check_mark,chat.postEphemeral "
	if err != nil || state["reaction"] != "x" || state["reaction_pending"] != "" || strings.Join(s.calls, ",") != want {
		t.Errorf("Render = %v, %v, calls %q, want %q", state, err, s.calls, want)
	}
}

// A failed link keeps the reaction Render wrote and no link for the run.
func TestRenderLinkFails(t *testing.T) {
	s := &standIn{answers: map[string]string{"chat.postEphemeral": `{"ok":false,"error":"user_not_in_channel"}`}}
	state, err := definition{}.Render(context.Background(), s.serve(t), messageOrigin(), []integrations.RunView{run("r1", integrations.PhaseWorking, integrations.OutcomeSuccess)})
	if !errors.Is(err, integrations.ErrFeedbackRefused) || state["reaction"] != "eyes" || state["link/r1"] != "" {
		t.Errorf("Render = %v, %v, want the reaction, no link and a refusal", state, err)
	}
}

func TestRenderErrorClasses(t *testing.T) {
	tests := []struct {
		name   string
		status int
		answer string
		want   error
	}{
		{"a 5xx", http.StatusInternalServerError, "", integrations.ErrFeedbackUnavailable},
		{"a 429", http.StatusTooManyRequests, "", integrations.ErrFeedbackUnavailable},
		{"ratelimited", 0, `{"ok":false,"error":"ratelimited"}`, integrations.ErrFeedbackUnavailable},
		{"internal_error", 0, `{"ok":false,"error":"internal_error"}`, integrations.ErrFeedbackUnavailable},
		{"missing_scope", 0, `{"ok":false,"error":"missing_scope"}`, integrations.ErrFeedbackRefused},
		{"message_not_found", 0, `{"ok":false,"error":"message_not_found"}`, integrations.ErrFeedbackRefused},
		{"a 403", http.StatusForbidden, "", integrations.ErrFeedbackRefused},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &standIn{status: tt.status, answers: map[string]string{"reactions.add": tt.answer}}
			_, err := definition{}.Render(context.Background(), s.serve(t), messageOrigin(), []integrations.RunView{run("r1", integrations.PhaseWorking, integrations.OutcomeSuccess)})
			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
	t.Run("a network failure", func(t *testing.T) {
		w := (&standIn{}).serve(t)
		w.APIURL = "http://127.0.0.1:1/api"
		_, err := definition{}.Render(context.Background(), w, messageOrigin(), []integrations.RunView{run("r1", integrations.PhaseWorking, integrations.OutcomeSuccess)})
		if !errors.Is(err, integrations.ErrFeedbackUnavailable) {
			t.Errorf("err = %v, want ErrFeedbackUnavailable", err)
		}
	})
}

// The bot token is minted whole, and kora's own messages already match no trigger.
func TestFeedbackMintAndAuthor(t *testing.T) {
	d := definition{}
	if d.Permissions(integrations.Origin{}) != nil || d.Author(integrations.Spec{}) != "" || d.Authored("mention", nil, "") {
		t.Errorf("Permissions %v Author %q Authored %v, want nil, empty and false", d.Permissions(integrations.Origin{}), d.Author(integrations.Spec{}), d.Authored("mention", nil, ""))
	}
}
