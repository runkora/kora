package skills

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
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
			"skills":[{"marketplace":"m","path":"p","name":"pdf","commit":"c","bundles":["a"],"files":[{"path":"SKILL.md","size":1,"sha":"s"}]}]}`)
	}))
	defer srv.Close()
	c := NewClient(srv.URL, func(context.Context) (string, error) { return "tok", nil }, logging.NewLoggerWithOutput(io.Discard))
	got, err := c.ResolveRunSkills(context.Background(), "example", []string{"a"})
	if err != nil || len(got.Skills) != 1 || got.Skills[0].Files[0].SHA != "s" || got.Bundles[0].Skills[0].Path != "p" {
		t.Fatalf("ResolveRunSkills = %+v, %v", got, err)
	}
	if gotBody["tenant_id"] != "example" || gotBody["agent"] != nil {
		t.Errorf("body = %v", gotBody)
	}
}

// FetchBlobs sends no credential without a token source, under the run's
// path: on an agent pod the identity-proxy adds the token and delegation.
func TestFetchBlobs(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method != http.MethodPost:
			http.NotFound(w, r)
		case r.URL.Path == "/run/denied/internal/v1/blobs":
			w.WriteHeader(http.StatusForbidden)
		case r.URL.Path == "/run/run-1/internal/v1/blobs":
			auth = r.Header.Get("Authorization")
			_, _ = io.WriteString(w, `{"blobs":{"s":"x"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL, nil, logging.NewLoggerWithOutput(io.Discard))
	req := BlobsRequest{Bundles: []string{"a"}, Skills: []BlobSkill{{Marketplace: "m", Commit: "c", Path: "p", SHAs: []string{"s"}}}}
	got, err := c.FetchBlobs(context.Background(), "run-1", req)
	if err != nil || got["s"] != "x" || auth != "" {
		t.Errorf("FetchBlobs = %v, %v, Authorization %q", got, err, auth)
	}
	if _, err := c.FetchBlobs(context.Background(), "denied", req); !errors.Is(err, ErrBundleForbidden) {
		t.Errorf("403 = %v, want ErrBundleForbidden", err)
	}
}

func TestFetchBlobsBatches(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		skills, files, calls int
		denyLast             bool
	}{
		{"at limit", 500, 0, 1, false},
		{"warm store still checks every skill", 501, 0, 2, false},
		{"many small files", 50, 490, 2, false},
		{"one large manifest", 1, 25000, 2, false},
		{"denial discards earlier batches", 501, 1, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := BlobsRequest{Bundles: []string{"a", "b"}}
			for i := range tc.skills {
				skill := BlobSkill{Marketplace: "test", Path: fmt.Sprintf("skills/s%d", i), Commit: strings.Repeat("a", 40), SHAs: []string{}}
				for j := range tc.files {
					skill.SHAs = append(skill.SHAs, fmt.Sprintf("%040x", i*tc.files+j))
				}
				req.Skills = append(req.Skills, skill)
			}
			var calls, skills int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				var part BlobsRequest
				data, err := io.ReadAll(r.Body)
				if err != nil || len(data) > MaxBlobsBody || json.Unmarshal(data, &part) != nil || len(part.Skills) > MaxBlobSkills || !slices.Equal(part.Bundles, req.Bundles) || r.URL.Path != "/run/run-1/internal/v1/blobs" {
					t.Errorf("bad request: %d bytes, %d skills, %v", len(data), len(part.Skills), err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				skills += len(part.Skills)
				if tc.denyLast && calls == tc.calls {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				blobs := map[string]string{}
				for _, s := range part.Skills {
					for _, sha := range s.SHAs {
						blobs[sha] = "ok"
					}
				}
				if err := json.NewEncoder(w).Encode(map[string]any{"blobs": blobs}); err != nil {
					t.Error(err)
				}
			}))
			c := NewClient(srv.URL, nil, logging.NewLoggerWithOutput(io.Discard))
			got, err := c.FetchBlobs(t.Context(), "run-1", req)
			srv.Close()
			if calls != tc.calls || skills < tc.skills {
				t.Fatalf("calls=%d skills=%d", calls, skills)
			}
			if tc.denyLast {
				if got != nil || !errors.Is(err, ErrBundleForbidden) {
					t.Errorf("partial response: %d blobs, %v", len(got), err)
				}
			} else if err != nil || len(got) != tc.skills*tc.files {
				t.Errorf("got %d blobs, %v", len(got), err)
			}
		})
	}
}
