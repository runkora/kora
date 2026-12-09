package skills

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/logging"
)

func TestBundleSlugs(t *testing.T) {
	var gotPath, gotTenant, gotAuth string
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotTenant, gotAuth = r.URL.Path, r.URL.Query().Get("tenant"), r.Header.Get("Authorization")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"bundles":["a","b"]}`)
	}))
	defer srv.Close()
	c := NewClient(srv.URL, func(context.Context) (string, error) { return "tok", nil }, logging.NewLoggerWithOutput(io.Discard))

	slugs, err := c.BundleSlugs(context.Background(), "example")
	if err != nil || !slices.Equal(slugs, []string{"a", "b"}) {
		t.Fatalf("BundleSlugs = %v, %v", slugs, err)
	}
	if gotPath != "/internal/v1/bundles" || gotTenant != "example" || gotAuth != "Bearer tok" {
		t.Errorf("path=%q tenant=%q auth=%q", gotPath, gotTenant, gotAuth)
	}
	status = http.StatusForbidden
	if _, err := c.BundleSlugs(context.Background(), "example"); !errors.Is(err, ErrUnexpectedStatus) {
		t.Errorf("403 = %v, want ErrUnexpectedStatus", err)
	}
}
