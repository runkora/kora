package limits

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/logging"
	mw "github.com/runkora/kora/backend/internal/platform/middleware"
	"github.com/runkora/kora/backend/internal/platform/token"
)

func TestLevel(t *testing.T) {
	for _, tc := range []struct {
		used, max int64
		want      int32
	}{
		{0, 10, 0},
		{4, 10, 0},
		{5, 10, 50},
		{7, 10, 50},
		{8, 10, 80},
		{9, 10, 80},
		{10, 10, 100},
		{12, 10, 100},
		{0, 0, 100},
		{1, 3, 0},
		{2, 3, 50},
	} {
		if got := Level(tc.used, tc.max); got != tc.want {
			t.Errorf("Level(%d, %d) = %d, want %d", tc.used, tc.max, got, tc.want)
		}
	}
}

// TestLevelFollowsLevels holds Level to the thresholds the limit events fire
// at: the level reported is the highest level Crossed reports from zero use,
// and it follows a change of Levels without a second edit.
func TestLevelFollowsLevels(t *testing.T) {
	for max := int64(1); max <= 40; max++ {
		for used := int64(0); used <= 2*max; used++ {
			var want int32
			if crossed := Crossed(0, used, max); len(crossed) > 0 {
				want = int32(crossed[len(crossed)-1])
			}
			if got := Level(used, max); got != want {
				t.Errorf("Level(%d, %d) = %d, Crossed from zero reaches %d", used, max, got, want)
			}
		}
	}

	prev := Levels
	t.Cleanup(func() { Levels = prev })
	Levels = [...]int{10, 40, 100}
	for _, tc := range []struct {
		used, max int64
		want      int32
	}{{0, 10, 0}, {1, 10, 10}, {3, 10, 10}, {4, 10, 40}, {9, 10, 40}, {10, 10, 100}, {0, 0, 100}} {
		if got := Level(tc.used, tc.max); got != tc.want {
			t.Errorf("Level(%d, %d) = %d with the levels 10, 40 and 100, want %d", tc.used, tc.max, got, tc.want)
		}
	}
}

// principalFromHeader stands in for token verification: X-Test-Principal holds "TYPE/name".
var principalFromHeader = mw.NewMiddleware(func(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := r.Header.Get("X-Test-Principal"); p != "" {
			typ, name, _ := strings.Cut(p, "/")
			claims := &token.PlatformClaims{Kora: token.KoraClaims{PrincipalType: token.PrincipalType(typ), DisplayName: name}}
			r = r.WithContext(token.WithClaims(r.Context(), claims))
		}
		next.ServeHTTP(w, r)
	})
})

func usageServer(t *testing.T, count Counter) *httptest.Server {
	t.Helper()
	logger := logging.NewLoggerWithOutput(io.Discard)
	c := NewUsageController(Triggers, count, principalFromHeader, logger)
	srv := httptest.NewServer(api.NewAPI(context.Background(), logger).Server(context.Background(), 0, "/", nil, c).Handler)
	t.Cleanup(srv.Close)
	return srv
}

func getUsage(t *testing.T, srv *httptest.Server, path, principal string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if principal != "" {
		req.Header.Set("X-Test-Principal", principal)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestUsageControllerCounts(t *testing.T) {
	var asked string
	srv := usageServer(t, func(_ context.Context, tenantID string) (int64, error) {
		asked = tenantID
		return 7, nil
	})
	code, body := getUsage(t, srv, UsageCountPath(Triggers)+"?tenant_id=acme", "SYSTEM/kora-agents")
	if code != http.StatusOK || !strings.Contains(body, `"used":7`) {
		t.Fatalf("got %d %s, want 200 with used 7", code, body)
	}
	if asked != "acme" {
		t.Errorf("counted tenant %q, want the caller-provided acme", asked)
	}
}

func TestUsageControllerRefusals(t *testing.T) {
	srv := usageServer(t, func(context.Context, string) (int64, error) { return 1, nil })
	for name, tc := range map[string]struct {
		path, principal string
		want            int
	}{
		"another system component": {UsageCountPath(Triggers) + "?tenant_id=acme", "SYSTEM/kora-triggers", http.StatusForbidden},
		"a human":                  {UsageCountPath(Triggers) + "?tenant_id=acme", "HUMAN/kora-agents", http.StatusForbidden},
		"no principal":             {UsageCountPath(Triggers) + "?tenant_id=acme", "", http.StatusForbidden},
		"no tenant":                {UsageCountPath(Triggers), "SYSTEM/kora-agents", http.StatusBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			if code, body := getUsage(t, srv, tc.path, tc.principal); code != tc.want {
				t.Errorf("status = %d (%s), want %d", code, body, tc.want)
			}
		})
	}
}

func TestUsageControllerCountFailure(t *testing.T) {
	srv := usageServer(t, func(context.Context, string) (int64, error) { return 0, errors.New("db down") })
	if code, _ := getUsage(t, srv, UsageCountPath(Triggers)+"?tenant_id=acme", "SYSTEM/kora-agents"); code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", code)
	}
}
