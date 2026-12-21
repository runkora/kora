package policy

import (
	"bytes"
	"context"
	"crypto/sha256"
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
		// shutdown polls with a context that has already ended.
		shutdown bool
	}{
		{name: "unchanged bundle records no span", body: v1, status: http.StatusOK, wantSpans: 0},
		{name: "changed bundle records a span", body: v2, status: http.StatusOK, wantSpans: 1, wantStatus: codes.Unset},
		{name: "poll cut off by shutdown records no span", body: v2, status: http.StatusInternalServerError, shutdown: true, wantSpans: 0},
		{name: "failed poll records an error span", body: v2, status: http.StatusInternalServerError, wantSpans: 1, wantStatus: codes.Error},
		{name: "evicting the bundle records a span", status: http.StatusNotFound, wantSpans: 1, wantStatus: codes.Unset},
		{name: "evicted tenant is not polled again", status: http.StatusNotFound, wantSpans: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body.Store(&tt.body)
			status.Store(int32(tt.status))
			before := len(recorder.Ended())

			ctx, cancel := context.WithCancel(context.Background())
			if tt.shutdown {
				cancel()
			}
			e.refreshAll(ctx)
			cancel()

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

// fakeClock is a manual clock. sleep advances it instead of waiting.
type fakeClock struct {
	mu    sync.Mutex
	t     time.Time
	slept []time.Duration
}

func newFakeClock() *fakeClock { return &fakeClock{t: time.Unix(1_000_000, 0)} }

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func (c *fakeClock) sleep(_ context.Context, d time.Duration) error {
	c.mu.Lock()
	c.slept = append(c.slept, d)
	c.t = c.t.Add(d)
	c.mu.Unlock()
	return nil
}

func newTestEngine(url string, clock *fakeClock) *engine {
	e := newEngine(url, time.Hour, logging.NewLoggerWithOutput(io.Discard))
	e.now, e.sleep = clock.now, clock.sleep
	return e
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
	clock := newFakeClock()
	e := newTestEngine(srv.URL, clock)
	ctx := context.Background()

	body.Store(&v1)
	if err := e.Refresh(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	first := e.bundles["t1"]
	if first == nil || fetches.Load() != 1 {
		t.Fatalf("bundle = %v, fetches = %d, want a bundle and 1 fetch", first, fetches.Load())
	}

	// A later denial gets a fresh fetch, but not sooner than the interval after the last one.
	clock.advance(100 * time.Millisecond)
	body.Store(&v2)
	if err := e.Refresh(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if fetches.Load() != 2 || e.bundles["t1"] == first {
		t.Errorf("fetches = %d, bundle replaced = %v, want 2 and true", fetches.Load(), e.bundles["t1"] != first)
	}
	if len(clock.slept) != 1 || clock.slept[0] != defaultForceInterval-100*time.Millisecond {
		t.Errorf("slept = %v, want the rest of the interval once", clock.slept)
	}

	// An unchanged bundle is fetched but not recompiled.
	second := e.bundles["t1"]
	clock.advance(2 * defaultForceInterval)
	if err := e.Refresh(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if fetches.Load() != 3 || e.bundles["t1"] != second {
		t.Errorf("fetches = %d, recompiled = %v, want 3 and false", fetches.Load(), e.bundles["t1"] != second)
	}
}

// A fetch already running when a denial happens may predate the grant, so
// Refresh must not return its result.
func TestEngineRefresh_DoesNotJoinFetchStartedBeforeCall(t *testing.T) {
	v1, v2 := testBundle(t, 1), testBundle(t, 2)
	var body atomic.Pointer[[]byte]
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	var fetches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := fetches.Add(1)
		got := *body.Load() // the bundle as it is when the fetch starts
		started <- struct{}{}
		if n == 1 {
			<-release
		}
		_, _ = w.Write(got)
	}))
	t.Cleanup(srv.Close)
	clock := newFakeClock()
	e := newTestEngine(srv.URL, clock)
	ctx := context.Background()

	body.Store(&v1)
	first := make(chan error, 1)
	go func() { first <- e.Refresh(ctx, "t1") }()
	<-started

	// The grant lands and the caller is denied while the first fetch runs.
	body.Store(&v2)
	clock.advance(time.Millisecond)
	second := make(chan error, 1)
	go func() { second <- e.Refresh(ctx, "t1") }()
	select {
	case err := <-second:
		t.Fatalf("second Refresh returned %v before the older fetch finished", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := <-second; err != nil {
		t.Fatal(err)
	}
	if fetches.Load() != 2 {
		t.Fatalf("fetches = %d, want 2", fetches.Load())
	}
	if got := e.bundles["t1"].digest; got != sha256.Sum256(v2) {
		t.Error("bundle is not the one fetched after the denial")
	}
}

// Overlapping fetches of one tenant: the one that started later wins, even if it ends first.
func TestEngineLoadBundle_NewerFetchWins(t *testing.T) {
	v1, v2 := testBundle(t, 1), testBundle(t, 2)
	var fetches atomic.Int32
	startedFirst := make(chan struct{})
	releaseFirst := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if fetches.Add(1) == 1 {
			close(startedFirst)
			<-releaseFirst
			_, _ = w.Write(v1)
			return
		}
		_, _ = w.Write(v2)
	}))
	t.Cleanup(srv.Close)
	clock := newFakeClock()
	e := newTestEngine(srv.URL, clock)
	ctx := context.Background()

	var staleChanged bool
	done := make(chan error, 1)
	go func() { var err error; staleChanged, err = e.loadBundle(ctx, "t1"); done <- err }()
	<-startedFirst
	clock.advance(time.Millisecond)
	// The second fetch is not blocked behind the first.
	changed, err := e.loadBundle(ctx, "t1")
	close(releaseFirst)
	if err != nil || !changed {
		t.Fatalf("newer load changed=%v, err=%v", changed, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if staleChanged {
		t.Error("stale fetch reported a change")
	}
	if got := e.bundles["t1"].digest; got != sha256.Sum256(v2) {
		t.Error("the older fetch overwrote the newer bundle")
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
	e := newTestEngine(srv.URL, newFakeClock())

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

// A refresh after shutdown starts no load.
func TestRefreshAll_StopsAtShutdown(t *testing.T) {
	fetched := make(chan struct{}, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fetched <- struct{}{} }))
	t.Cleanup(srv.Close)
	e := newEngine(srv.URL, time.Hour, logging.NewLoggerWithOutput(io.Discard))
	e.bundles = map[string]*tenantBundle{"t1": {}, "t2": {}, "t3": {}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e.refreshAll(ctx)
	select {
	case <-fetched:
		t.Error("refresh after shutdown fetched a bundle")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestEngineLoadBundle_UnchangedFetchBeatsOlderPoll(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusNotModified} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			current := testBundle(t, 2)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
				if status == http.StatusOK {
					_, _ = w.Write(current)
				}
			}))
			t.Cleanup(srv.Close)
			clock := newFakeClock()
			e := newTestEngine(srv.URL, clock)
			old := clock.now()
			if _, err := e.compileBundle(t.Context(), "t1", current, "current", old); err != nil {
				t.Fatal(err)
			}
			clock.advance(time.Second)
			if _, err := e.loadBundle(t.Context(), "t1"); err != nil {
				t.Fatal(err)
			}
			if _, err := e.compileBundle(t.Context(), "t1", testBundle(t, 1), "old", old); err != nil {
				t.Fatal(err)
			}
			if e.bundles["t1"].digest != sha256.Sum256(current) {
				t.Fatal("older poll replaced the confirmed bundle")
			}
		})
	}
}
