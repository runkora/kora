package sessionmanager

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// Pod IPs are reused, so no call may ride a connection opened by an earlier
// call: it could lead to the previous holder of the IP.
func TestClient_OpensNewConnectionPerCall(t *testing.T) {
	var conns atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			conns.Add(1)
		}
	}
	srv.Start()
	t.Cleanup(srv.Close)

	c := NewClient(logging.NewLoggerWithOutput(io.Discard), staticToken("tok"))
	const calls = 5
	for range calls {
		if err := c.SendMessage(context.Background(), Pod{URL: srv.URL}, "run-1", "hello", 0, false, nil); err != nil {
			t.Fatalf("SendMessage: %v", err)
		}
	}
	if got := conns.Load(); got != calls {
		t.Fatalf("connections = %d, want %d", got, calls)
	}
}

func TestCreateSession_ForbiddenCode(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want bool
	}{
		{"bundle code", `{"code":"skill_bundle_forbidden","message":"no"}`, true},
		{"other code", `{"code":"forbidden","message":"no"}`, false},
		{"not json", `nope`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)
			c := NewClient(logging.NewLoggerWithOutput(io.Discard), staticToken("tok"))
			err := c.CreateSession(context.Background(), Pod{URL: srv.URL}, CreateSessionRequest{RunID: "run-1"})
			var se *StatusError
			if !errors.As(err, &se) || se.StatusCode != http.StatusForbidden {
				t.Fatalf("err = %v, want a 403 StatusError", err)
			}
			if got := errors.Is(err, ErrSkillBundleForbidden); got != tc.want {
				t.Errorf("Is ErrSkillBundleForbidden = %v, want %v", got, tc.want)
			}
			if !tc.want && !errors.Is(err, ErrUnexpectedStatus) {
				t.Errorf("err = %v, want ErrUnexpectedStatus", err)
			}
		})
	}
}

func TestCreateSession_TruncatedForbiddenBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "128")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":"skill_bundle_forbidden"}`))
	}))
	t.Cleanup(srv.Close)
	c := NewClient(logging.NewLoggerWithOutput(io.Discard), staticToken("tok"))
	err := c.CreateSession(t.Context(), Pod{URL: srv.URL}, CreateSessionRequest{RunID: "run-1"})
	if !errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, ErrSkillBundleForbidden) || errors.Is(err, ErrUnexpectedStatus) {
		t.Fatalf("expected only the body read error, got %v", err)
	}
}
