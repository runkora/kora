package slack

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/clients/httpclient"
	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// slackStub answers each Web API method with the body set for it.
func slackStub(t *testing.T, answers map[string]string, check func(r *http.Request)) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		check(r)
		body, ok := answers[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestOpenIDToken(t *testing.T) {
	answers := map[string]string{"/api/openid.connect.token": `{"ok":true,"access_token":"xoxp-1","id_token":"ey"}`}
	server := slackStub(t, answers, func(r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.Method != http.MethodPost || r.PostForm.Get("client_secret") != "s3cret" || r.PostForm.Get("code") != "code-1" ||
			r.PostForm.Get("client_id") != "401.501" || r.PostForm.Get("redirect_uri") != "https://console.example/cb" {
			t.Errorf("request = %s %v", r.Method, r.PostForm)
		}
	})
	client := NewClientWith(httpclient.New("test", logging.NewLogger(), 5*time.Second))
	exchange := func() (string, error) {
		return client.OpenIDToken(context.Background(), server.URL+"/api/openid.connect.token", "401.501", "s3cret", "code-1", "https://console.example/cb")
	}
	if tok, err := exchange(); err != nil || tok != "xoxp-1" {
		t.Errorf("OpenIDToken = %q, %v", tok, err)
	}
	// Slack refuses with status 200 and ok false.
	answers["/api/openid.connect.token"] = `{"ok":false,"error":"invalid_code"}`
	if _, err := exchange(); !errors.Is(err, ErrRefused) {
		t.Errorf("a refused code = %v, want ErrRefused", err)
	}
}

// The client identity uses refuses a declared URL that reaches a private address.
func TestNewClient_RefusesPrivateAddresses(t *testing.T) {
	reached := false
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer server.Close()
	client := NewClient(logging.NewLogger(), "kora-tenant-example", nil)

	if _, err := client.OpenIDToken(context.Background(), server.URL+"/api/openid.connect.token", "a", "b", "c", "d"); !errors.Is(err, integrations.ErrAddressRefused) {
		t.Errorf("OpenIDToken to loopback = %v, want ErrAddressRefused", err)
	}
	if reached {
		t.Error("a refused call reached the server")
	}
}

// A long error string from a declared endpoint is cut before it is wrapped and logged.
func TestCall_BoundsTheProviderError(t *testing.T) {
	server := slackStub(t, map[string]string{"/api/users.info": `{"ok":false,"error":"` + strings.Repeat("x", 5000) + `"}`}, func(*http.Request) {})
	_, err := NewClientWith(httpclient.New("test", logging.NewLogger(), 5*time.Second)).UsersInfo(context.Background(), server.URL+"/api", "xoxb-1", "U1")
	if !errors.Is(err, ErrRefused) || len(err.Error()) > 200 {
		t.Errorf("error = %d bytes, %v, want ErrRefused within 200 bytes", len(err.Error()), errors.Is(err, ErrRefused))
	}
}
