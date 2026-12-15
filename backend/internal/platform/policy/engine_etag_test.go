package policy

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// TestLoadBundle_SendsIfNoneMatch covers polls of one tenant: the engine sends
// the ETag it holds, keeps its bundle on a 304, and takes a new ETag for the
// same bytes without compiling them again.
func TestLoadBundle_SendsIfNoneMatch(t *testing.T) {
	v1, v2 := testBundle(t, 1), testBundle(t, 2)
	type served struct {
		body []byte
		etag string
	}
	var current atomic.Pointer[served]
	var gotIfNoneMatch []string
	var fullBodies int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s := current.Load()
		gotIfNoneMatch = append(gotIfNoneMatch, r.Header.Get("If-None-Match"))
		w.Header().Set("ETag", s.etag)
		if r.Header.Get("If-None-Match") == s.etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		fullBodies++
		_, _ = w.Write(s.body)
	}))
	t.Cleanup(srv.Close)
	e := newEngine(srv.URL, time.Hour, logging.NewLoggerWithOutput(io.Discard))
	ctx := context.Background()

	for i, step := range []struct {
		served
		changed     bool
		ifNoneMatch string
		fullBodies  int
	}{
		{served{v1, `"a"`}, true, "", 1},
		{served{v1, `"a"`}, false, `"a"`, 1},
		{served{v1, `"b"`}, false, `"a"`, 2},
		{served{v1, `"b"`}, false, `"b"`, 2},
		{served{v2, `"c"`}, true, `"b"`, 3},
		{served{v2, `"c"`}, false, `"c"`, 3},
	} {
		current.Store(&step.served)
		changed, err := e.loadBundle(ctx, "t1")
		if err != nil {
			t.Fatalf("poll %d: %v", i, err)
		}
		got := e.bundles["t1"].revision
		if changed != step.changed || gotIfNoneMatch[i] != step.ifNoneMatch || got != step.etag || fullBodies != step.fullBodies {
			t.Errorf("poll %d: changed=%t If-None-Match=%q revision=%q full bodies=%d, want %t %q %q %d",
				i, changed, gotIfNoneMatch[i], got, fullBodies, step.changed, step.ifNoneMatch, step.etag, step.fullBodies)
		}
	}
}
