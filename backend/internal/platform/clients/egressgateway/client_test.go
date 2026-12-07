package egressgateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

func newClient(t *testing.T, logs *bytes.Buffer, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	tok := func(context.Context) (string, error) { return "self-token", nil }
	return NewClient(srv.URL+"/api/v1", tok, logging.NewLoggerWithOutput(logs))
}

func TestMintConnectionToken(t *testing.T) {
	var logs bytes.Buffer
	c := newClient(t, &logs, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/internal/connections/github-example-org/token" || r.Header.Get("Authorization") != "Bearer self-token" {
			t.Errorf("request %s %s auth %q", r.Method, r.URL.Path, r.Header.Get("Authorization"))
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["tenant_id"] != "example" {
			t.Errorf("body %v (%v)", body, err)
		}
		_, _ = w.Write([]byte(`{"token":"ghs_minted","expires_at":"2026-12-01T10:30:00Z"}`))
	})
	tok, err := c.MintConnectionToken(context.Background(), "example", "github-example-org")
	if err != nil || tok.Token != "ghs_minted" || tok.ExpiresAt.IsZero() {
		t.Errorf("MintConnectionToken = %+v, %v", tok, err)
	}
}

func TestMintConnectionTokenRefused(t *testing.T) {
	var logs bytes.Buffer
	refused := newClient(t, &logs, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":"forbidden","message":"connection does not belong to an integration"}`))
	})
	if _, err := refused.MintConnectionToken(context.Background(), "example", "standalone"); !errors.Is(err, ErrUnexpectedStatus) || errors.Is(err, ErrUnavailable) {
		t.Errorf("a 403: err = %v, want ErrUnexpectedStatus and not ErrUnavailable", err)
	}
	down := newClient(t, &logs, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	if _, err := down.MintConnectionToken(context.Background(), "example", "github"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a 502: err = %v, want ErrUnavailable", err)
	}
	closed := NewClient("http://127.0.0.1:1/api/v1", func(context.Context) (string, error) { return "self", nil }, logging.NewLoggerWithOutput(&logs))
	if _, err := closed.MintConnectionToken(context.Background(), "example", "github"); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a refused connection: err = %v, want ErrUnavailable", err)
	}
	empty := newClient(t, &logs, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{}`)) })
	if _, err := empty.MintConnectionToken(context.Background(), "example", "github"); !errors.Is(err, ErrMissingToken) {
		t.Errorf("an empty response: err = %v, want ErrMissingToken", err)
	}
}

func TestMintNarrowedToken(t *testing.T) {
	c := newClient(t, &bytes.Buffer{}, func(w http.ResponseWriter, r *http.Request) {
		var body mintRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.TenantID != "example" || len(body.Permissions) != 1 || body.Permissions["statuses"] != "write" {
			t.Errorf("body %+v (%v)", body, err)
		}
		_, _ = w.Write([]byte(`{"token":"ghs_narrow","expires_at":"2026-12-01T10:30:00Z"}`))
	})
	tok, err := c.MintNarrowedToken(context.Background(), "example", "github-example-org", map[string]string{"statuses": "write"})
	if err != nil || tok.Token != "ghs_narrow" {
		t.Errorf("MintNarrowedToken = %+v, %v", tok, err)
	}
}
