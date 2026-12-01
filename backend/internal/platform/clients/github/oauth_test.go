package github

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

func TestExchangeOAuthCode(t *testing.T) {
	var answer string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/login/oauth/access_token" || r.Header.Get("Accept") != "application/json" {
			t.Errorf("request = %s %s, Accept %q", r.Method, r.URL.Path, r.Header.Get("Accept"))
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		for key, want := range map[string]string{"client_id": "Iv1.abc", "client_secret": "s3cret", "code": "code-1", "redirect_uri": "https://console.example/cb"} {
			if r.PostForm.Get(key) != want {
				t.Errorf("%s = %q, want %q", key, r.PostForm.Get(key), want)
			}
		}
		_, _ = w.Write([]byte(answer))
	}))
	defer server.Close()
	client := NewClient("", logging.NewLogger())
	exchange := func() (string, error) {
		return client.ExchangeOAuthCode(context.Background(), server.URL+"/login/oauth/access_token", "Iv1.abc", "s3cret", "code-1", "https://console.example/cb")
	}

	answer = `{"access_token":"ghu_1","token_type":"bearer"}`
	if tok, err := exchange(); err != nil || tok != "ghu_1" {
		t.Errorf("ExchangeOAuthCode = %q, %v", tok, err)
	}
	// GitHub refuses a code with status 200 and an error field.
	answer = `{"error":"bad_verification_code","error_description":"The code passed is incorrect or expired."}`
	if _, err := exchange(); !errors.Is(err, ErrOAuthRefused) {
		t.Errorf("a refused code = %v, want ErrOAuthRefused", err)
	}
	answer = `{}`
	if _, err := exchange(); !errors.Is(err, ErrMissingToken) {
		t.Errorf("an answer with no token = %v, want ErrMissingToken", err)
	}
	// An error field that is not an error code, such as an echoed secret, stays out of the error.
	answer = `{"error":"client_secret=3f9c2a71b0"}`
	if _, err := exchange(); !errors.Is(err, ErrOAuthRefused) || strings.Contains(err.Error(), "3f9c2a71b0") {
		t.Errorf("an echoed secret = %v, want ErrOAuthRefused without the secret", err)
	}
}

func TestGetAuthenticatedUser(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/user" || r.Header.Get("Authorization") != "Bearer ghu_1" {
			t.Errorf("request = %s, Authorization %q", r.URL.Path, r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"id":583231,"login":"dana-lee"}`))
	}))
	defer server.Close()

	user, err := NewClient("", logging.NewLogger()).GetAuthenticatedUser(context.Background(), server.URL+"/api/v3/", "ghu_1")
	if err != nil || user.ID != 583231 || user.Login != "dana-lee" {
		t.Errorf("GetAuthenticatedUser = %+v, %v", user, err)
	}
}

// The clients identity and the egress gateway build for a declared URL refuse
// one that reaches a private address, by address or by a name that resolves to it.
func TestNewSignInClient_RefusesPrivateAddresses(t *testing.T) {
	reached := false
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer server.Close()
	client := NewSignInClient(logging.NewLogger(), "kora-tenant-example", nil)

	if _, err := client.ExchangeOAuthCode(context.Background(), server.URL+"/login/oauth/access_token", "a", "b", "c", "d"); !errors.Is(err, integrations.ErrAddressRefused) {
		t.Errorf("ExchangeOAuthCode to loopback = %v, want ErrAddressRefused", err)
	}
	endpoint := NewEndpointClient(strings.Replace(server.URL, "127.0.0.1", "localhost", 1), "kora-tenant-example", nil, logging.NewLogger())
	if _, err := endpoint.GetInstallationPermissions(context.Background(), "app-jwt", 42); !errors.Is(err, integrations.ErrAddressRefused) {
		t.Errorf("GetInstallationPermissions at a name that resolves to loopback = %v, want ErrAddressRefused", err)
	}
	if reached {
		t.Error("a refused call reached the server")
	}
}
