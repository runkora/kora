package policy

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

// TestLoadBundle_SendsIfNoneMatch covers polls of one tenant: the engine sends
// the ETag it holds, keeps its compiled bundle on a 304 and on the same bytes
// under a new ETag, sends none without an ETag, and reloads after an eviction.
func TestLoadBundle_SendsIfNoneMatch(t *testing.T) {
	v1, v2 := testBundle(t, 1), testBundle(t, 2)
	type served struct {
		status int
		body   []byte
		etag   string
	}
	var current atomic.Pointer[served]
	var gotIfNoneMatch []string
	var fullBodies int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s := current.Load()
		gotIfNoneMatch = append(gotIfNoneMatch, r.Header.Get("If-None-Match"))
		if s.status != http.StatusOK {
			w.WriteHeader(s.status)
			return
		}
		if s.etag != "" {
			w.Header().Set("ETag", s.etag)
			if r.Header.Get("If-None-Match") == s.etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
		fullBodies++
		_, _ = w.Write(s.body)
	}))
	t.Cleanup(srv.Close)
	var logs bytes.Buffer
	e := newEngine(srv.URL, time.Hour, logging.NewLoggerWithOutput(&logs))
	ctx := context.Background()

	var compiledAt time.Time
	for i, step := range []struct {
		name string
		served
		changed     bool
		ifNoneMatch string
		fullBodies  int
		compiles    int
	}{
		{"first load", served{http.StatusOK, v1, `"a"`}, true, "", 1, 1},
		{"unchanged", served{http.StatusOK, v1, `"a"`}, false, `"a"`, 1, 1},
		{"same bytes, new ETag", served{http.StatusOK, v1, `"b"`}, false, `"a"`, 2, 1},
		{"unchanged under the new ETag", served{http.StatusOK, v1, `"b"`}, false, `"b"`, 2, 1},
		{"changed, no ETag", served{http.StatusOK, v2, ""}, true, `"b"`, 3, 2},
		{"unchanged, no ETag to send", served{http.StatusOK, v2, ""}, false, "", 4, 2},
		{"evicted", served{status: http.StatusNotFound}, true, "", 4, 2},
		{"reloaded after eviction", served{http.StatusOK, v2, `"c"`}, true, "", 5, 3},
	} {
		current.Store(&step.served)
		changed, err := e.loadBundle(ctx, "t1")
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if changed != step.changed || gotIfNoneMatch[i] != step.ifNoneMatch || fullBodies != step.fullBodies {
			t.Errorf("%s: changed=%t If-None-Match=%q full bodies=%d, want %t %q %d",
				step.name, changed, gotIfNoneMatch[i], fullBodies, step.changed, step.ifNoneMatch, step.fullBodies)
		}
		if got := strings.Count(logs.String(), "bundle loaded"); got != step.compiles {
			t.Errorf("%s: compiles = %d, want %d", step.name, got, step.compiles)
		}
		tb := e.bundles["t1"]
		if step.status == http.StatusNotFound {
			if tb != nil {
				t.Errorf("%s: bundle still loaded", step.name)
			}
			continue
		}
		if tb.revision != step.etag {
			t.Errorf("%s: revision = %q, want %q", step.name, tb.revision, step.etag)
		}
		// A step that compiles nothing keeps the compiled queries of the step before.
		if !step.changed && !tb.loadedAt.Equal(compiledAt) {
			t.Errorf("%s: bundle compiled at %v, want the bundle compiled at %v", step.name, tb.loadedAt, compiledAt)
		}
		compiledAt = tb.loadedAt
	}
}
