package bundle

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestWriteBundle_IfNoneMatch(t *testing.T) {
	cached := &CachedBundle{Data: []byte("bundle-bytes"), Revision: "example-42", CompiledAt: time.Unix(0, 0)}

	tests := []struct {
		name        string
		ifNoneMatch string
		wantStatus  int
		wantBody    string
	}{
		{name: "matching etag", ifNoneMatch: `"example-42"`, wantStatus: http.StatusNotModified},
		{name: "weak matching etag", ifNoneMatch: `W/"example-42"`, wantStatus: http.StatusNotModified},
		{name: "match in a list", ifNoneMatch: `"example-41", "example-42"`, wantStatus: http.StatusNotModified},
		{name: "wildcard", ifNoneMatch: `*`, wantStatus: http.StatusNotModified},
		{name: "older etag", ifNoneMatch: `"example-41"`, wantStatus: http.StatusOK, wantBody: "bundle-bytes"},
		{name: "unquoted revision", ifNoneMatch: `example-42`, wantStatus: http.StatusOK, wantBody: "bundle-bytes"},
		{name: "no header", wantStatus: http.StatusOK, wantBody: "bundle-bytes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/api/v1/policy/bundles/gateway", nil)
			if tt.ifNoneMatch != "" {
				r.Header.Set("If-None-Match", tt.ifNoneMatch)
			}
			w := httptest.NewRecorder()

			writeBundle(w, r, cached)

			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", w.Code, tt.wantStatus)
			}
			if got := w.Body.String(); got != tt.wantBody {
				t.Errorf("body = %q, want %q", got, tt.wantBody)
			}
			if got := w.Header().Get("ETag"); got != `"example-42"` {
				t.Errorf("ETag = %q, want %q", got, `"example-42"`)
			}
		})
	}
}
