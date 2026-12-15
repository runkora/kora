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

// TestLoadBundle_SendsIfNoneMatch covers a poll of an unchanged bundle: the
// engine sends the ETag it loaded and keeps its bundle on a 304.
func TestLoadBundle_SendsIfNoneMatch(t *testing.T) {
	v1, v2 := testBundle(t, 1), testBundle(t, 2)
	var current atomic.Pointer[[]byte]
	current.Store(&v1)
	etags := map[*[]byte]string{&v1: `"t1-v1"`, &v2: `"t1-v2"`}
	var gotIfNoneMatch []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := current.Load()
		gotIfNoneMatch = append(gotIfNoneMatch, r.Header.Get("If-None-Match"))
		w.Header().Set("ETag", etags[body])
		if r.Header.Get("If-None-Match") == etags[body] {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		_, _ = w.Write(*body)
	}))
	t.Cleanup(srv.Close)
	e := newEngine(srv.URL, time.Hour, logging.NewLoggerWithOutput(io.Discard))
	ctx := context.Background()

	for i, want := range []struct {
		body        *[]byte
		changed     bool
		ifNoneMatch string
		revision    string
	}{
		{&v1, true, "", `"t1-v1"`},
		{&v1, false, `"t1-v1"`, `"t1-v1"`},
		{&v2, true, `"t1-v1"`, `"t1-v2"`},
		{&v2, false, `"t1-v2"`, `"t1-v2"`},
	} {
		current.Store(want.body)
		changed, err := e.loadBundle(ctx, "t1")
		if err != nil {
			t.Fatalf("poll %d: %v", i, err)
		}
		if changed != want.changed || gotIfNoneMatch[i] != want.ifNoneMatch || e.bundles["t1"].revision != want.revision {
			t.Errorf("poll %d: changed=%t If-None-Match=%q revision=%q, want %t %q %q",
				i, changed, gotIfNoneMatch[i], e.bundles["t1"].revision, want.changed, want.ifNoneMatch, want.revision)
		}
	}
}
