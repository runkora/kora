package slack

import (
	"reflect"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

func TestSlackObjects(t *testing.T) {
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
			got := a.Objects("mention", slackChatDoc(t, tc.payload))
			if tc.want == "" {
				if len(got) != 0 {
					t.Fatalf("links = %+v, want none", got)
				}
				return
			}
			obj := Thread("T1", "C1", "1700000000.000100")
			want := []integrations.LinkedSource{{Kind: "trigger", URL: tc.want, Label: "Slack thread", Provider: "slack", Object: &obj}}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("links = %+v, want %+v", got, want)
			}
		})
	}
}

func TestThreadKey(t *testing.T) {
	if got := Thread("T1", "C1", "1700000000.000100").Key(); got != "slack:T1/C1/1700000000.000100" {
		t.Errorf("key = %s", got)
	}
}
