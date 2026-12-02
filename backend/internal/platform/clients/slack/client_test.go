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

func TestOAuthV2Access(t *testing.T) {
	answers := map[string]string{"/api/oauth.v2.access": `{"ok":true,"access_token":"xoxb-bot","team":{"id":"T1"},"authed_user":{"id":"U1","access_token":"xoxp-1"}}`}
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
	exchange := func() (UserGrant, error) {
		return client.OAuthV2Access(context.Background(), server.URL+"/api/oauth.v2.access", "401.501", "s3cret", "code-1", "https://console.example/cb")
	}
	// The fields of the grant are checked through the account reader.
	if _, err := exchange(); err != nil {
		t.Errorf("OAuthV2Access = %v", err)
	}
	// Slack refuses with status 200 and ok false.
	answers["/api/oauth.v2.access"] = `{"ok":false,"error":"invalid_code"}`
	if _, err := exchange(); !errors.Is(err, ErrRefused) {
		t.Errorf("a refused code = %v, want ErrRefused", err)
	}
}

// A 429, and ok false with ratelimited, come back as ErrRateLimited with Slack's Retry-After.
func TestRateLimitCarriesRetryAfter(t *testing.T) {
	for name, answer := range map[string]func(w http.ResponseWriter){
		"429": func(w http.ResponseWriter) {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
		},
		"ok false": func(w http.ResponseWriter) {
			w.Header().Set("Retry-After", "30")
			_, _ = w.Write([]byte(`{"ok":false,"error":"ratelimited"}`))
		},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { answer(w) }))
			defer server.Close()
			err := NewClientWith(httpclient.New("test", logging.NewLogger(), 5*time.Second)).ReactionsAdd(context.Background(), server.URL, "xoxb-1", "C1", "1.2", "eyes")
			var limited *RateLimitError
			if !errors.Is(err, ErrRateLimited) || !errors.As(err, &limited) || limited.RetryAfter != 30*time.Second {
				t.Fatalf("err = %v, want ErrRateLimited with Retry-After 30s", err)
			}
			if got := err.Error(); got != "Slack rate limited this call. Retry after 30 seconds." {
				t.Errorf("message = %q", got)
			}
		})
	}

	// Without integer seconds the agent is told to retry later.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "Wed, 21 Oct 2026 07:28:00 GMT")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	err := NewClientWith(httpclient.New("test", logging.NewLogger(), 5*time.Second)).ReactionsAdd(context.Background(), server.URL, "xoxb-1", "C1", "1.2", "eyes")
	if !errors.Is(err, ErrRateLimited) || err.Error() != "Slack rate limited this call. Retry later." {
		t.Errorf("err = %v, want the retry later text", err)
	}
}

// The client identity uses refuses a declared URL that reaches a private address.
func TestNewClient_RefusesPrivateAddresses(t *testing.T) {
	reached := false
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer server.Close()
	client := NewClient(logging.NewLogger(), "kora-tenant-example", nil)

	if _, err := client.OAuthV2Access(context.Background(), server.URL+"/api/oauth.v2.access", "a", "b", "c", "d"); !errors.Is(err, integrations.ErrAddressRefused) {
		t.Errorf("OAuthV2Access to loopback = %v, want ErrAddressRefused", err)
	}
	if reached {
		t.Error("a refused call reached the server")
	}
}

// An error field from a declared endpoint reaches the error only as an error code.
func TestCall_KeepsOnlyAnErrorCode(t *testing.T) {
	answers := map[string]string{"/api/users.info": `{"ok":false,"error":"xoxb-3f9c2a71b0"}`}
	server := slackStub(t, answers, func(*http.Request) {})
	client := NewClientWith(httpclient.New("test", logging.NewLogger(), 5*time.Second))
	_, err := client.UsersInfo(context.Background(), server.URL+"/api", "xoxb-1", "U1")
	if !errors.Is(err, ErrRefused) || strings.Contains(err.Error(), "3f9c2a71b0") {
		t.Errorf("an echoed token = %v, want ErrRefused without the token", err)
	}
	answers["/api/users.info"] = `{"ok":false,"error":"missing_scope"}`
	if _, err = client.UsersInfo(context.Background(), server.URL+"/api", "xoxb-1", "U1"); !strings.HasSuffix(err.Error(), ": missing_scope") {
		t.Errorf("an error code = %v, want it kept", err)
	}
}
