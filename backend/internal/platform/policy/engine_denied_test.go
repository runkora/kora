package policy

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/open-policy-agent/opa/v1/bundle"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

func grantsBundle(t *testing.T, grants map[string]any) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := bundle.NewWriter(&buf).Write(bundle.Bundle{Data: map[string]any{"grants": grants}}); err != nil {
		t.Fatalf("write bundle: %v", err)
	}
	return buf.Bytes()
}

// TestTenantDenied covers each answer the bundle endpoint can give. Only a
// bundle carrying the denied flag denies the tenant. A failure is an error, never a denial or an allow.
func TestTenantDenied(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		body       []byte
		closed     bool
		wantDenied bool
		wantErr    bool
	}{
		{name: "no bundle", status: http.StatusNotFound},
		{name: "normal bundle", status: http.StatusOK, body: grantsBundle(t, map[string]any{"grants": []any{}})},
		{name: "denied bundle", status: http.StatusOK, body: grantsBundle(t, map[string]any{"grants": []any{}, "denied": true}), wantDenied: true},
		{name: "unloadable bundle", status: http.StatusOK, body: []byte("not a bundle"), wantErr: true},
		{name: "unreachable endpoint", closed: true, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write(tt.body)
			}))
			t.Cleanup(srv.Close)
			if tt.closed {
				srv.Close()
			}
			e := newEngine(srv.URL, time.Hour, logging.NewLoggerWithOutput(io.Discard))

			denied, err := e.TenantDenied(context.Background(), "tenant-1")
			if (err != nil) != tt.wantErr || denied != tt.wantDenied {
				t.Errorf("TenantDenied = %v, %v, want denied %v and error %v", denied, err, tt.wantDenied, tt.wantErr)
			}
		})
	}
}
