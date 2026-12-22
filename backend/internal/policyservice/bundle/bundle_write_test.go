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

// The gateway handler answers 304 to the current revision and 200 to an older one.
func TestServeGatewayHTTPNotModified(t *testing.T) {
	s := newAuthServer(t, authRegistry)
	s.compiler.cfg.TrustDomain = "example.test"
	cached, err := s.compiler.CompileGateway([]string{"a"}, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for ifNoneMatch, want := range map[string]int{`"` + cached.Revision + `"`: http.StatusNotModified, `"gateway-0"`: http.StatusOK} {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/policy/bundles/gateway", nil)
		r.Header.Set("If-None-Match", ifNoneMatch)
		w := httptest.NewRecorder()
		r.Header.Set("X-Forwarded-Client-Cert", "URI=spiffe://example.test/system/opa-gateway")
		s.ServeGatewayHTTP(w, r)
		if w.Code != want {
			t.Errorf("If-None-Match %s: status = %d, want %d", ifNoneMatch, w.Code, want)
		}
	}
}

// A caller refused for the tenant gets 403 even when it names the current revision.
func TestServeHTTPRefusesBeforeNotModified(t *testing.T) {
	s := newAuthServer(t, authRegistry)
	req := httptest.NewRequest(http.MethodGet, "/bundles/a", nil)
	req.SetPathValue("tenant_id", "a")
	req.RemoteAddr = "10.0.0.5:1"
	req.Header.Set("x-forwarded-client-cert", uri("/tenant/kora-tenant-b/agent/x"))
	req.Header.Set("If-None-Match", `"`+s.compiler.Get("a").Revision+`"`)
	w := httptest.NewRecorder()

	s.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusForbidden)
	}
}
