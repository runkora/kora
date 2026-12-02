package slack

import (
	"reflect"
	"testing"

	agentsclient "github.com/runkora/kora/backend/internal/platform/clients/agents"
)

func TestSlackSourceLinks(t *testing.T) {
	a := &slackAdapter{}
	const base = "https://app.slack.com/client/T1/C1/thread/"
	tests := []struct {
		name, payload, want string
	}{
		{"top-level message", `{"team_id":"T1","event":{"type":"app_mention","user":"u1","ts":"1700000000.000100","channel":"C1"}}`, base + "C1-1700000000.000100"},
		{"thread reply", `{"team_id":"T1","event":{"type":"app_mention","user":"u1","ts":"1700000000.000200","thread_ts":"1700000000.000100","channel":"C1"}}`, base + "C1-1700000000.000100"},
		{"direct message", `{"team_id":"T1","event":{"type":"message","channel_type":"im","user":"u1","ts":"1700000000.000100","channel":"C1"}}`, base + "C1-1700000000.000100"},
		{"no workspace", `{"event":{"type":"app_mention","user":"u1","ts":"1700000000.000100","channel":"C1"}}`, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := a.SourceLinks("mention", slackChatDoc(t, tc.payload))
			if tc.want == "" {
				if len(got) != 0 {
					t.Fatalf("links = %+v, want none", got)
				}
				return
			}
			want := []agentsclient.RunSource{{Kind: "trigger", URL: tc.want, Label: "Slack thread", Provider: "slack"}}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("links = %+v, want %+v", got, want)
			}
		})
	}
}
