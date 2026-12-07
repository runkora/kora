package triggers

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

func TestCountTriggers(t *testing.T) {
	var gotPath, gotTenant, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotTenant, gotAuth = r.URL.Path, r.URL.Query().Get("tenant_id"), r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"used":12}`)
	}))
	t.Cleanup(srv.Close)
	c := NewClient(srv.URL, func(context.Context) (string, error) { return "tok", nil }, logging.NewLoggerWithOutput(io.Discard))

	n, err := c.CountTriggers(context.Background(), "acme")
	if err != nil || n != 12 {
		t.Fatalf("CountTriggers = %d, %v, want 12", n, err)
	}
	if gotPath != "/api/v1/internal/usage/triggers" || gotTenant != "acme" || gotAuth != "Bearer tok" {
		t.Errorf("request = %s tenant %q auth %q", gotPath, gotTenant, gotAuth)
	}
}

func TestCountTriggersFailures(t *testing.T) {
	status := http.StatusForbidden
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"code":"forbidden"}`)
	}))
	t.Cleanup(srv.Close)
	logger := logging.NewLoggerWithOutput(io.Discard)

	c := NewClient(srv.URL, func(context.Context) (string, error) { return "tok", nil }, logger)
	for _, st := range []int{http.StatusForbidden, http.StatusInternalServerError} {
		status = st
		if _, err := c.CountTriggers(context.Background(), "acme"); err == nil {
			t.Errorf("status %d returned no error", st)
		}
	}

	noToken := NewClient(srv.URL, func(context.Context) (string, error) { return "", errors.New("no token") }, logger)
	if _, err := noToken.CountTriggers(context.Background(), "acme"); err == nil {
		t.Error("a failed token source returned no error")
	}
}
