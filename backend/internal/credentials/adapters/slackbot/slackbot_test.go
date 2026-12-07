package slackbot_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/runkora/kora/backend/internal/credentials"
	"github.com/runkora/kora/backend/internal/credentials/adapters/slackbot"
)

const botToken = "xoxb-test-token"

type stubSecrets struct {
	token []byte
	err   error
}

func (s stubSecrets) Resolve(context.Context, string) ([]byte, error) { return s.token, s.err }

func open(t *testing.T, s stubSecrets) credentials.Connector {
	t.Helper()
	c, err := slackbot.New(s).Open(credentials.Connection{Name: "slack-engineering", Adapter: credentials.AdapterSlackBot, SecretRef: "ref"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAdapter_TypeAndActions(t *testing.T) {
	a := slackbot.New(stubSecrets{})
	if a.Type() != credentials.AdapterSlackBot || len(a.Actions()) != 0 {
		t.Errorf("Type = %q, Actions = %v", a.Type(), a.Actions())
	}
}

// No agent request is classified, whatever its method or path.
func TestClassifyRefusesEveryRequest(t *testing.T) {
	c := open(t, stubSecrets{token: []byte(botToken)})
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		req := httptest.NewRequest(method, "https://slack.com/api/chat.postMessage", nil)
		if _, err := c.Classify(req); !errors.Is(err, credentials.ErrUnsupportedAction) {
			t.Errorf("Classify(%s) err = %v, want ErrUnsupportedAction", method, err)
		}
	}
	if _, err := c.Mint(context.Background(), credentials.CallerIdentity{}); err == nil {
		t.Error("Mint returned a credential for an agent request")
	}
}

func TestMintStandalone(t *testing.T) {
	cred, err := open(t, stubSecrets{token: []byte(botToken + "\n")}).(credentials.StandaloneMinter).
		MintStandalone(context.Background(), map[string]string{"checks": "write"})
	if err != nil || cred.Token != botToken || !cred.ExpiresAt.IsZero() || len(cred.Headers) != 0 {
		t.Errorf("MintStandalone = %+v, %v", cred, err)
	}

	boom := errors.New("boom")
	if _, err := open(t, stubSecrets{err: boom}).(credentials.StandaloneMinter).MintStandalone(context.Background(), nil); !errors.Is(err, boom) {
		t.Errorf("a resolve failure: err = %v, want it wrapped", err)
	}
	if _, err := open(t, stubSecrets{token: []byte(" \n")}).(credentials.StandaloneMinter).MintStandalone(context.Background(), nil); !errors.Is(err, slackbot.ErrEmptySecret) {
		t.Errorf("a blank token: err = %v, want ErrEmptySecret", err)
	}
}
