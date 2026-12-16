package policy

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/open-policy-agent/opa/v1/bundle"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func testBundle(t *testing.T, version int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := bundle.NewWriter(&buf).Write(bundle.Bundle{Data: map[string]any{"version": version}}); err != nil {
		t.Fatalf("write bundle: %v", err)
	}
	return buf.Bytes()
}

func TestRefresh_SpansOnlyOnChangeOrFailure(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	otel.SetTracerProvider(provider)
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })

	v1, v2 := testBundle(t, 1), testBundle(t, 2)
	var body atomic.Pointer[[]byte]
	var status atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if code := int(status.Load()); code != http.StatusOK {
			w.WriteHeader(code)
			return
		}
		_, _ = w.Write(*body.Load())
	}))
	t.Cleanup(srv.Close)

	e := newEngine(srv.URL, time.Hour, logging.NewLoggerWithOutput(io.Discard))
	body.Store(&v1)
	status.Store(http.StatusOK)
	if _, err := e.loadBundle(context.Background(), "tenant-1"); err != nil {
		t.Fatalf("initial load: %v", err)
	}

	tests := []struct {
		name       string
		body       []byte
		status     int
		wantSpans  int
		wantStatus codes.Code
	}{
		{name: "unchanged bundle records no span", body: v1, status: http.StatusOK, wantSpans: 0},
		{name: "changed bundle records a span", body: v2, status: http.StatusOK, wantSpans: 1, wantStatus: codes.Unset},
		{name: "failed poll records an error span", body: v2, status: http.StatusInternalServerError, wantSpans: 1, wantStatus: codes.Error},
		{name: "evicting the bundle records a span", status: http.StatusNotFound, wantSpans: 1, wantStatus: codes.Unset},
		{name: "evicted tenant is not polled again", status: http.StatusNotFound, wantSpans: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body.Store(&tt.body)
			status.Store(int32(tt.status))
			before := len(recorder.Ended())

			e.refreshAll(context.Background())

			spans := recorder.Ended()[before:]
			if len(spans) != tt.wantSpans {
				t.Fatalf("spans = %d, want %d", len(spans), tt.wantSpans)
			}
			if tt.wantSpans == 1 && spans[0].Status().Code != tt.wantStatus {
				t.Errorf("status = %v, want %v", spans[0].Status().Code, tt.wantStatus)
			}
		})
	}
}

func TestEngineRefresh_LoadsChangeAndThrottles(t *testing.T) {
	v1, v2 := testBundle(t, 1), testBundle(t, 2)
	var body atomic.Pointer[[]byte]
	var fetches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fetches.Add(1)
		_, _ = w.Write(*body.Load())
	}))
	t.Cleanup(srv.Close)
	e := newEngine(srv.URL, time.Hour, logging.NewLoggerWithOutput(io.Discard))
	ctx := context.Background()

	body.Store(&v1)
	if err := e.Refresh(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	first := e.bundles["t1"]
	if first == nil || fetches.Load() != 1 {
		t.Fatalf("bundle = %v, fetches = %d, want a bundle and 1 fetch", first, fetches.Load())
	}

	// Inside the throttle window nothing is fetched, even though the bundle changed.
	body.Store(&v2)
	if err := e.Refresh(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if fetches.Load() != 1 {
		t.Fatalf("fetches = %d inside the throttle window, want 1", fetches.Load())
	}

	// After the window the changed bundle is loaded.
	e.forceMu.Lock()
	e.force["t1"].started = time.Now().Add(-2 * forceRefreshInterval)
	e.forceMu.Unlock()
	if err := e.Refresh(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if fetches.Load() != 2 || e.bundles["t1"] == first {
		t.Errorf("fetches = %d, bundle replaced = %v, want 2 and true", fetches.Load(), e.bundles["t1"] != first)
	}

	// An unchanged bundle is fetched but not recompiled.
	second := e.bundles["t1"]
	e.forceMu.Lock()
	e.force["t1"].started = time.Now().Add(-2 * forceRefreshInterval)
	e.forceMu.Unlock()
	if err := e.Refresh(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if fetches.Load() != 3 || e.bundles["t1"] != second {
		t.Errorf("fetches = %d, recompiled = %v, want 3 and false", fetches.Load(), e.bundles["t1"] != second)
	}
}

// Concurrent refreshes of one tenant share one fetch.
func TestEngineRefresh_ConcurrentCallersShareFetch(t *testing.T) {
	v1 := testBundle(t, 1)
	release := make(chan struct{})
	var fetches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fetches.Add(1)
		<-release
		_, _ = w.Write(v1)
	}))
	t.Cleanup(srv.Close)
	e := newEngine(srv.URL, time.Hour, logging.NewLoggerWithOutput(io.Discard))

	var wg sync.WaitGroup
	errs := make(chan error, 5)
	for range 5 {
		wg.Go(func() { errs <- e.Refresh(context.Background(), "t1") })
	}
	for fetches.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if fetches.Load() != 1 || e.bundles["t1"] == nil {
		t.Errorf("fetches = %d, bundle loaded = %v, want 1 and true", fetches.Load(), e.bundles["t1"] != nil)
	}
}
