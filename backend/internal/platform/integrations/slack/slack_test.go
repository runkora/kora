package slack

import (
	"testing"

	"github.com/runkora/kora/backend/internal/platform/connections"
	"github.com/runkora/kora/backend/internal/platform/integrations"
)

func TestConnection(t *testing.T) {
	bot := integrations.SecretKeyRef{Name: "slack-engineering", Key: "bot-token"}
	for name, tc := range map[string]struct {
		spec integrations.Spec
		want integrations.ConnectionSpec
	}{
		"a bot token": {
			spec: integrations.Spec{Slack: &integrations.SlackSpec{TeamID: "T04E8R1LP", BotTokenRef: &bot}},
			want: integrations.ConnectionSpec{Adapter: connections.AdapterSlackBot, Secret: bot},
		},
		"a declared API endpoint": {
			spec: integrations.Spec{Slack: &integrations.SlackSpec{BotTokenRef: &bot}, Endpoints: integrations.Endpoints{API: "https://slack.example.com/api"}},
			want: integrations.ConnectionSpec{Adapter: connections.AdapterSlackBot, Secret: bot},
		},
		"no bot token":  {spec: integrations.Spec{Slack: &integrations.SlackSpec{TeamID: "T04E8R1LP"}}},
		"no slack spec": {},
	} {
		t.Run(name, func(t *testing.T) {
			got := definition{}.Connection(tc.spec)
			if got.Adapter != tc.want.Adapter || got.BaseHost != "" || got.Secret != tc.want.Secret || got.Config != nil {
				t.Errorf("Connection = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// The connection serves no host, so it conflicts with no other connection,
// including another Slack workspace's and a declared apikey one on slack.com.
func TestConnectionConflictsWithNone(t *testing.T) {
	bot := integrations.SecretKeyRef{Name: "slack-engineering", Key: "bot-token"}
	c := definition{}.Connection(integrations.Spec{Slack: &integrations.SlackSpec{BotTokenRef: &bot}})
	self := connections.Identity{Adapter: c.Adapter, BaseHost: c.BaseHost}
	for _, other := range []connections.Identity{self, {Adapter: connections.AdapterAPIKey, BaseHost: "slack.com"}} {
		if connections.Conflict(self, other) {
			t.Errorf("Conflict(%+v, %+v) = true", self, other)
		}
	}
}
