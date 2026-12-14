package usage

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

func TestCount(t *testing.T) {
	for _, name := range []string{"triggers", "roles"} {
		var gotPath, gotTenant, gotAuth string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath, gotTenant, gotAuth = r.URL.Path, r.URL.Query().Get("tenant_id"), r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"used":12}`)
		}))
		t.Cleanup(srv.Close)
		c := NewClient(srv.URL, name, func(context.Context) (string, error) { return "tok", nil }, logging.NewLoggerWithOutput(io.Discard))

		n, err := c.Count(context.Background(), "acme")
		if err != nil || n != 12 {
			t.Fatalf("Count(%s) = %d, %v, want 12", name, n, err)
		}
		if gotPath != "/api/v1/internal/usage/"+name || gotTenant != "acme" || gotAuth != "Bearer tok" {
			t.Errorf("%s request = %s tenant %q auth %q", name, gotPath, gotTenant, gotAuth)
		}
	}
}

func TestCountFailures(t *testing.T) {
	status := http.StatusForbidden
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"code":"forbidden"}`)
	}))
	t.Cleanup(srv.Close)
	logger := logging.NewLoggerWithOutput(io.Discard)

	c := NewClient(srv.URL, "triggers", func(context.Context) (string, error) { return "tok", nil }, logger)
	for _, st := range []int{http.StatusForbidden, http.StatusInternalServerError} {
		status = st
		if _, err := c.Count(context.Background(), "acme"); !errors.Is(err, ErrUnexpectedStatus) {
			t.Errorf("status %d returned %v, want ErrUnexpectedStatus", st, err)
		}
	}

	noToken := NewClient(srv.URL, "triggers", func(context.Context) (string, error) { return "", errors.New("no token") }, logger)
	if _, err := noToken.Count(context.Background(), "acme"); err == nil {
		t.Error("a failed token source returned no error")
	}
}
