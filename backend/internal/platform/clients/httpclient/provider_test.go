package httpclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

var (
	errTestNotFound   = errors.New("not found")
	errTestUnexpected = errors.New("unexpected")
	errTestRefused    = errors.New("refused")
	testErrs          = ProviderErrors{NotFound: errTestNotFound, Unexpected: errTestUnexpected, Refused: errTestRefused}
)

// A token endpoint's refusal, an answer with no token and a server error each
// map to the provider's sentinel.
func TestExchangeAuthorizationCode(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   error
		token  string
	}{
		{"token", http.StatusOK, `{"access_token":"tok"}`, nil, "tok"},
		{"bad request", http.StatusBadRequest, `{"error":"invalid_grant"}`, errTestRefused, ""},
		{"unauthorized", http.StatusUnauthorized, ``, errTestRefused, ""},
		{"no token", http.StatusOK, `{"error":"invalid_grant"}`, errTestRefused, ""},
		{"server error", http.StatusInternalServerError, ``, errTestUnexpected, ""},
		{"not found", http.StatusNotFound, ``, errTestNotFound, ""},
	}
	for _, tt := range tests {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.FormValue("grant_type") != "authorization_code" || r.FormValue("code") != "c1" {
				w.WriteHeader(http.StatusTeapot)
				return
			}
			w.WriteHeader(tt.status)
			_, _ = w.Write([]byte(tt.body))
		}))
		b := New("test", logging.NewLogger(), 5*time.Second)
		token, err := b.ExchangeAuthorizationCode(context.Background(), server.URL+"/oauth/token", "id", "secret", "c1", "https://console.example/cb", testErrs)
		server.Close()
		if token != tt.token || (tt.want == nil) != (err == nil) || (tt.want != nil && !errors.Is(err, tt.want)) {
			t.Errorf("%s: = %q, %v; want %q, %v", tt.name, token, err, tt.token, tt.want)
		}
	}
	if _, err := New("test", logging.NewLogger(), time.Second).ExchangeAuthorizationCode(context.Background(), "not a url", "", "", "", "", testErrs); !errors.Is(err, ErrBuildRequest) {
		t.Errorf("relative token URL = %v, want ErrBuildRequest", err)
	}
}
