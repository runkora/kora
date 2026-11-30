package httpclient

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/integrations"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

const declaredNS = "kora-tenant-example"

var declaredPins = map[string]string{"fake.kora-tenant-example.svc": "10.43.0.5"}

// The control decides on the resolved address and the host that was dialed.
func TestDeclaredEndpointControl(t *testing.T) {
	tests := []struct {
		host, address string
		allowed       bool
	}{
		{"ghe.example.org", "140.82.112.3:443", true},
		{"ghe.example.org", "[2606:50c0:8000::154]:443", true},
		{"ghe.example.org", "10.43.0.5:443", false},
		{"ghe.example.org", "169.254.169.254:80", false},
		{"ghe.example.org", "[::ffff:10.0.0.1]:443", false},
		{"fake.kora-tenant-example.svc", "10.43.0.5:8080", true},
		{"fake.kora-tenant-example.svc", "10.43.0.9:8080", false},
		{"fake.kora-tenant-example.svc", "127.0.0.1:8080", false},
		{"fake.kora-tenant-example.svc", "169.254.169.254:80", false},
		{"unverified.kora-tenant-example.svc", "10.43.0.5:8080", false},
		{"kora-identity.kora-system.svc", "10.43.0.9:80", false},
		{"ghe.example.org", "not-an-address", false},
	}
	for _, tt := range tests {
		err := declaredEndpointControl(tt.host, declaredNS, declaredPins)("tcp", tt.address, nil)
		if tt.allowed && err != nil {
			t.Errorf("%s at %s = %v, want allowed", tt.host, tt.address, err)
		}
		if !tt.allowed && !errors.Is(err, integrations.ErrAddressRefused) {
			t.Errorf("%s at %s = %v, want ErrAddressRefused", tt.host, tt.address, err)
		}
	}
}

// A server on loopback is never reached, by a public name or by address.
func TestDeclaredEndpointClientRefusesLoopback(t *testing.T) {
	reached := false
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer srv.Close()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := NewDeclaredEndpointClient(declaredNS, declaredPins, 5*time.Second)
	// localhost resolves to loopback: the name is checked at connect time, not as text.
	for _, target := range []string{srv.URL, "http://localhost:" + u.Port()} {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, target, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		if !errors.Is(err, integrations.ErrAddressRefused) {
			t.Errorf("GET %s = %v, want ErrAddressRefused", target, err)
		}
	}
	if reached {
		t.Error("the loopback server was reached")
	}

	base := NewForDeclaredEndpoint("test", logging.NewLoggerWithOutput(io.Discard), 5*time.Second, declaredNS, declaredPins)
	if base.httpClient.CheckRedirect == nil || base.httpClient.Transport.(*http.Transport).Proxy != nil || !base.httpClient.Transport.(*http.Transport).DisableKeepAlives {
		t.Error("the Base client does not carry the declared endpoint transport")
	}
}

func TestDeclaredEndpointRedirects(t *testing.T) {
	request := func(raw string) *http.Request {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Request{URL: u}
	}
	first := request("https://ghe.example.org/login/oauth/access_token")
	tests := []struct {
		name    string
		to      string
		hops    int
		refused bool
	}{
		{"same host", "https://ghe.example.org/other", 1, false},
		{"another host", "https://evil.example.org/other", 1, true},
		{"an internal address", "https://169.254.169.254/latest", 1, true},
		{"another port", "https://ghe.example.org:8443/other", 1, true},
		{"a downgrade to http", "http://ghe.example.org/other", 1, true},
		{"too many hops", "https://ghe.example.org/other", maxDeclaredRedirects, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			via := []*http.Request{first}
			for len(via) < tt.hops {
				via = append(via, first)
			}
			err := checkDeclaredRedirect(request(tt.to), via)
			if tt.refused != errors.Is(err, ErrRedirectRefused) {
				t.Errorf("redirect to %s after %d hops = %v, want refused %v", tt.to, tt.hops, err, tt.refused)
			}
		})
	}
}
