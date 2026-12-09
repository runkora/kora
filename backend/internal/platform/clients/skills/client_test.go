package skills

import (
	"context"
	"encoding/json"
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

func TestResolveRunSkills(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/internal/v1/runs/skills" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_, _ = io.WriteString(w, `{"bundles":[{"slug":"a","name":"A","skills":[{"marketplace":"m","path":"p"}]}],
			"skills":[{"marketplace":"m","path":"p","name":"pdf","commit":"c","bundles":["a"],"files":{"SKILL.md":"x"}}]}`)
	}))
	defer srv.Close()
	c := NewClient(srv.URL, func(context.Context) (string, error) { return "tok", nil }, logging.NewLoggerWithOutput(io.Discard))
	got, err := c.ResolveRunSkills(context.Background(), "example", []string{"a"})
	if err != nil || len(got.Skills) != 1 || got.Skills[0].Files["SKILL.md"] != "x" || got.Bundles[0].Skills[0].Path != "p" {
		t.Fatalf("ResolveRunSkills = %+v, %v", got, err)
	}
	if gotBody["tenant_id"] != "example" {
		t.Errorf("body = %v", gotBody)
	}
}
