package inferencegw

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"
	"github.com/redis/go-redis/v9"

	"github.com/runkora/kora/backend/internal/platform/declarative"
	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// fakeRateRedis is an in-memory stand-in for rateLimitOps that applies the
// semantics of rateLimitScript: INCR, then EXPIRE on the first increment.
type fakeRateRedis struct {
	mu     sync.Mutex
	counts map[string]int64
	ttls   map[string]int
	calls  int
	err    error
}

func newFakeRateRedis() *fakeRateRedis {
	return &fakeRateRedis{counts: map[string]int64{}, ttls: map[string]int{}}
}

func (f *fakeRateRedis) Eval(ctx context.Context, script string, keys []string, args ...any) *redis.Cmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	cmd := redis.NewCmd(ctx)
	if f.err != nil {
		cmd.SetErr(f.err)
		return cmd
	}
	if script != rateLimitScript {
		cmd.SetErr(errors.New("unexpected script"))
		return cmd
	}
	f.counts[keys[0]]++
	if f.counts[keys[0]] == 1 {
		f.ttls[keys[0]] = args[0].(int)
	}
	cmd.SetVal(f.counts[keys[0]])
	return cmd
}

func newTestLimiter(rdb rateLimitOps, available func() bool) *RedisRequestLimiter {
	return &RedisRequestLimiter{rdb: rdb, available: available, logger: logging.NewLoggerWithOutput(io.Discard)}
}

func chatParams(model string) openai.ChatCompletionNewParams {
	return openai.ChatCompletionNewParams{Model: model}
}

func embeddingParams(model string) openai.EmbeddingNewParams {
	return openai.EmbeddingNewParams{Model: model}
}

func responsesParams(model string) responses.ResponseNewParams {
	return responses.ResponseNewParams{Model: model}
}

func messageParams(model string) anthropic.MessageNewParams {
	return anthropic.MessageNewParams{Model: anthropic.Model(model)}
}

var rateTestNow = time.Date(2026, 12, 7, 10, 0, 20, 0, time.UTC)

func TestRedisRequestLimiter_AllowsUpToTheLimitThenRefuses(t *testing.T) {
	t.Parallel()
	rdb := newFakeRateRedis()
	l := newTestLimiter(rdb, nil)
	for i := range 3 {
		ok, _, err := l.Allow(context.Background(), "acme", 3, rateTestNow)
		if err != nil || !ok {
			t.Fatalf("request %d: ok=%v err=%v, want allowed", i+1, ok, err)
		}
	}
	ok, retry, err := l.Allow(context.Background(), "acme", 3, rateTestNow)
	if err != nil || ok {
		t.Fatalf("fourth request: ok=%v err=%v, want refused", ok, err)
	}
	if retry != 40*time.Second {
		t.Errorf("retryAfter = %v, want the 40s left in the minute", retry)
	}
}

func TestRedisRequestLimiter_WindowRollover(t *testing.T) {
	t.Parallel()
	rdb := newFakeRateRedis()
	l := newTestLimiter(rdb, nil)
	if ok, _, _ := l.Allow(context.Background(), "acme", 1, rateTestNow); !ok {
		t.Fatal("first request refused")
	}
	if ok, _, _ := l.Allow(context.Background(), "acme", 1, rateTestNow.Add(10*time.Second)); ok {
		t.Fatal("second request in the same minute allowed")
	}
	next := rateTestNow.Add(41 * time.Second)
	if ok, _, _ := l.Allow(context.Background(), "acme", 1, next); !ok {
		t.Fatal("first request of the next minute refused")
	}
	if len(rdb.counts) != 2 {
		t.Errorf("keys = %v, want one per minute", rdb.counts)
	}
}

func TestRedisRequestLimiter_KeyAndTTL(t *testing.T) {
	t.Parallel()
	rdb := newFakeRateRedis()
	l := newTestLimiter(rdb, nil)
	for range 3 {
		_, _, _ = l.Allow(context.Background(), "acme", 5, rateTestNow)
	}
	key := "rl:rpm:acme:" + strconv.FormatInt(rateTestNow.Unix()/60, 10)
	if rdb.counts[key] != 3 {
		t.Fatalf("counts = %v, want 3 under %s", rdb.counts, key)
	}
	if rdb.ttls[key] != 120 {
		t.Errorf("ttl = %d, want 120", rdb.ttls[key])
	}
}

func TestRedisRequestLimiter_TenantsCountSeparately(t *testing.T) {
	t.Parallel()
	l := newTestLimiter(newFakeRateRedis(), nil)
	if ok, _, _ := l.Allow(context.Background(), "a", 1, rateTestNow); !ok {
		t.Fatal("a refused")
	}
	if ok, _, _ := l.Allow(context.Background(), "a", 1, rateTestNow); ok {
		t.Fatal("a allowed past its limit")
	}
	if ok, _, _ := l.Allow(context.Background(), "b", 1, rateTestNow); !ok {
		t.Fatal("b refused for a's requests")
	}
}

func TestRedisRequestLimiter_FailsOpen(t *testing.T) {
	t.Parallel()
	t.Run("redis unavailable skips the call", func(t *testing.T) {
		t.Parallel()
		rdb := newFakeRateRedis()
		l := newTestLimiter(rdb, func() bool { return false })
		ok, _, err := l.Allow(context.Background(), "acme", 1, rateTestNow)
		if !ok || err != nil {
			t.Fatalf("ok=%v err=%v, want allowed without error", ok, err)
		}
		if rdb.calls != 0 {
			t.Errorf("redis calls = %d, want 0", rdb.calls)
		}
	})
	t.Run("redis error allows and reports", func(t *testing.T) {
		t.Parallel()
		rdb := newFakeRateRedis()
		rdb.err = errors.New("boom")
		l := newTestLimiter(rdb, nil)
		ok, _, err := l.Allow(context.Background(), "acme", 1, rateTestNow)
		if !ok || err == nil {
			t.Fatalf("ok=%v err=%v, want allowed with the error", ok, err)
		}
	})
}

func TestRedisRequestLimiter_LogsOncePerTransition(t *testing.T) {
	t.Parallel()
	var buf strings.Builder
	rdb := newFakeRateRedis()
	l := &RedisRequestLimiter{rdb: rdb, logger: logging.NewLoggerWithOutput(&buf)}
	rdb.err = errors.New("boom")
	for range 3 {
		_, _, _ = l.Allow(context.Background(), "acme", 1, rateTestNow)
	}
	if n := strings.Count(buf.String(), "not enforced"); n != 1 {
		t.Errorf("degraded lines = %d, want 1\n%s", n, buf.String())
	}
	rdb.err = nil
	_, _, _ = l.Allow(context.Background(), "acme", 1, rateTestNow)
	if !strings.Contains(buf.String(), "recovered") {
		t.Errorf("no recovery line\n%s", buf.String())
	}
}

// ── service ─────────────────────────────────────────────────────────────────

type fakeLimitSource map[string]declarative.Limits

func (f fakeLimitSource) TenantLimits(id string) (declarative.Limits, bool) {
	l, ok := f[id]
	return l, ok
}

type stubLimiter struct {
	mu      sync.Mutex
	allow   bool
	err     error
	retry   time.Duration
	tenants []string
	limits  []int32
}

func (s *stubLimiter) Allow(_ context.Context, tenantID string, limit int32, _ time.Time) (bool, time.Duration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tenants = append(s.tenants, tenantID)
	s.limits = append(s.limits, limit)
	return s.allow, s.retry, s.err
}

func rpm(n int32) declarative.Limits { return declarative.Limits{RequestsPerMinute: &n} }

func rateLimitedService(t *testing.T, limits tenantLimitSource, lim requestLimiter) (*Service, *mockInferenceUsageRepository, *mockSpendCounter) {
	t.Helper()
	vms := []VirtualModel{{Family: "anthropic", Name: "claude-sonnet-4-6", Enabled: true}}
	repo := newMockUsageRepo()
	spend := &mockSpendCounter{}
	svc := NewService(allow(), buildTestRouter(vms), NewNopPricingCache(), repo, spend, logging.NewLoggerWithOutput(io.Discard))
	return svc.WithRateLimit(limits, lim), repo, spend
}

func TestCheckRateLimit(t *testing.T) {
	t.Parallel()
	p := principal{TenantID: "acme"}
	tests := []struct {
		name      string
		limits    tenantLimitSource
		limiter   *stubLimiter
		wantErr   bool
		wantCalls int
	}{
		{"no limit set calls nothing", fakeLimitSource{"acme": {}}, &stubLimiter{allow: false}, false, 0},
		{"unknown tenant calls nothing", fakeLimitSource{}, &stubLimiter{allow: false}, false, 0},
		{"within limit", fakeLimitSource{"acme": rpm(5)}, &stubLimiter{allow: true}, false, 1},
		{"over limit", fakeLimitSource{"acme": rpm(5)}, &stubLimiter{allow: false, retry: 7 * time.Second}, true, 1},
		{"limiter error fails open", fakeLimitSource{"acme": rpm(5)}, &stubLimiter{allow: true, err: errors.New("down")}, false, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			svc, _, _ := rateLimitedService(t, tt.limits, tt.limiter)
			err := svc.checkRateLimit(context.Background(), p)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr && !errors.Is(err, ErrRateLimited) {
				t.Errorf("err = %v, want ErrRateLimited", err)
			}
			if len(tt.limiter.tenants) != tt.wantCalls {
				t.Errorf("limiter calls = %d, want %d", len(tt.limiter.tenants), tt.wantCalls)
			}
		})
	}
}

func TestCheckRateLimit_NoLimiterConfigured(t *testing.T) {
	t.Parallel()
	svc := NewService(allow(), buildTestRouter(nil), NewNopPricingCache(), nil, nil, logging.NewLoggerWithOutput(io.Discard))
	if err := svc.checkRateLimit(context.Background(), principal{TenantID: "acme"}); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
}

// Each of the eight entry points refuses before the budget check, writes no
// usage row, and never reaches a provider.
func TestRateLimit_RefusesAtEveryEntryPoint(t *testing.T) {
	t.Parallel()
	calls := map[string]func(*Service, context.Context) error{
		"chat": func(s *Service, ctx context.Context) error {
			_, err := s.ChatCompletion(ctx, chatParams("anthropic/claude-sonnet-4-6"))
			return err
		},
		"chat stream": func(s *Service, ctx context.Context) error {
			_, err := s.ChatCompletionStream(ctx, chatParams("anthropic/claude-sonnet-4-6"))
			return err
		},
		"embeddings": func(s *Service, ctx context.Context) error {
			_, err := s.Embeddings(ctx, embeddingParams("anthropic/claude-sonnet-4-6"))
			return err
		},
		"systemone": func(s *Service, ctx context.Context) error {
			_, err := s.SystemOne(ctx, "anthropic/claude-sonnet-4-6", []byte(`{}`), time.Second)
			return err
		},
		"responses": func(s *Service, ctx context.Context) error {
			_, err := s.Responses(ctx, responsesParams("anthropic/claude-sonnet-4-6"))
			return err
		},
		"responses stream": func(s *Service, ctx context.Context) error {
			_, err := s.ResponsesStream(ctx, responsesParams("anthropic/claude-sonnet-4-6"))
			return err
		},
		"messages": func(s *Service, ctx context.Context) error {
			_, err := s.AnthropicMessages(ctx, messageParams("anthropic/claude-sonnet-4-6"))
			return err
		},
		"messages stream": func(s *Service, ctx context.Context) error {
			_, err := s.AnthropicMessagesStream(ctx, messageParams("anthropic/claude-sonnet-4-6"))
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			lim := &stubLimiter{allow: false, retry: 12 * time.Second}
			svc, repo, spend := rateLimitedService(t, fakeLimitSource{"tenant-1": rpm(9)}, lim)
			err := call(svc, token.WithClaims(context.Background(), testClaims("tenant-1")))
			if !errors.Is(err, ErrRateLimited) {
				t.Fatalf("err = %v, want ErrRateLimited", err)
			}
			if len(lim.limits) != 1 || lim.limits[0] != 9 {
				t.Errorf("limiter saw limits %v, want [9]", lim.limits)
			}
			if len(repo.records) != 0 {
				t.Errorf("usage rows = %d, want none", len(repo.records))
			}
			if spend.lastScopes.TenantID != "" {
				t.Errorf("budget counter was read: %+v", spend.lastScopes)
			}
		})
	}
}

// Tenant isolation: tenant-1 is over its limit and tenant-2 is not limited.
func TestRateLimit_OtherTenantUnaffected(t *testing.T) {
	t.Parallel()
	lim := &stubLimiter{allow: false}
	svc, _, _ := rateLimitedService(t, fakeLimitSource{"tenant-1": rpm(1)}, lim)
	if err := svc.checkRateLimit(context.Background(), principal{TenantID: "tenant-1"}); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("tenant-1 err = %v, want ErrRateLimited", err)
	}
	if err := svc.checkRateLimit(context.Background(), principal{TenantID: "tenant-2"}); err != nil {
		t.Fatalf("tenant-2 err = %v, want nil", err)
	}
	if len(lim.tenants) != 1 {
		t.Errorf("limiter calls = %v, want one for tenant-1 only", lim.tenants)
	}
}

// ── wire shapes ─────────────────────────────────────────────────────────────

func TestInferenceErrorResponse_RateLimited(t *testing.T) {
	t.Parallel()
	resp := inferenceErrorResponse(&rateLimitedError{limit: 60, retryAfter: 1500 * time.Millisecond})
	if resp.StatusCode != http.StatusTooManyRequests || resp.Code != "LIMIT_EXCEEDED" {
		t.Fatalf("status=%d code=%q, want 429 LIMIT_EXCEEDED", resp.StatusCode, resp.Code)
	}
	if !strings.Contains(resp.Message, "60 requests per minute") {
		t.Errorf("message = %q, want it to name the limit", resp.Message)
	}
	if resp.Details["limit"] != "requests_per_minute" || resp.Details["max"] != int32(60) {
		t.Errorf("details = %#v", resp.Details)
	}
	h := http.Header{}
	resp.SetRetryAfter(h)
	if got := h.Get("Retry-After"); got != "2" {
		t.Errorf("Retry-After = %q, want 2 (rounded up)", got)
	}
}

func TestInferenceErrorResponse_RateLimitedBareSentinel(t *testing.T) {
	t.Parallel()
	resp := inferenceErrorResponse(ErrRateLimited)
	if resp.StatusCode != http.StatusTooManyRequests || resp.Code != "LIMIT_EXCEEDED" {
		t.Fatalf("status=%d code=%q", resp.StatusCode, resp.Code)
	}
	h := http.Header{}
	resp.SetRetryAfter(h)
	if h.Get("Retry-After") != "" {
		t.Errorf("Retry-After = %q, want none without a wait", h.Get("Retry-After"))
	}
}

func rateLimitedHandlerEnv(t *testing.T) *Controller {
	t.Helper()
	lim := &stubLimiter{allow: false, retry: 25 * time.Second}
	svc, _, _ := rateLimitedService(t, fakeLimitSource{"tenant-1": rpm(30)}, lim)
	return &Controller{svc: svc, logger: logging.NewLoggerWithOutput(io.Discard)}
}

func postAs(h http.HandlerFunc, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req = req.WithContext(token.WithClaims(req.Context(), testClaims("tenant-1")))
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

func TestRateLimit_PlatformErrorShape(t *testing.T) {
	t.Parallel()
	c := rateLimitedHandlerEnv(t)
	cases := map[string]struct {
		h    http.HandlerFunc
		body string
	}{
		"chat":        {c.handleChatCompletions, `{"model":"anthropic/claude-sonnet-4-6","messages":[{"role":"user","content":"hi"}]}`},
		"chat stream": {c.handleChatCompletions, `{"model":"anthropic/claude-sonnet-4-6","stream":true,"messages":[{"role":"user","content":"hi"}]}`},
		"systemone":   {c.handleSystemOne, `{"model":"anthropic/claude-sonnet-4-6","state":"x","questions":{"q1":{"type":"noul","instructions":"x"}}}`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rec := postAs(tc.h, tc.body)
			if rec.Code != http.StatusTooManyRequests {
				t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Retry-After"); got != "25" {
				t.Errorf("Retry-After = %q, want 25", got)
			}
			var body struct {
				Code    string         `json:"code"`
				Message string         `json:"message"`
				Details map[string]any `json:"details"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.Code != "LIMIT_EXCEEDED" || body.Details["limit"] != "requests_per_minute" || body.Details["max"] != float64(30) {
				t.Errorf("body = %+v", body)
			}
		})
	}
}

func TestRateLimit_AnthropicErrorShape(t *testing.T) {
	t.Parallel()
	c := rateLimitedHandlerEnv(t)
	for name, body := range map[string]string{
		"messages":        `{"model":"anthropic/claude-sonnet-4-6","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`,
		"messages stream": `{"model":"anthropic/claude-sonnet-4-6","max_tokens":10,"stream":true,"messages":[{"role":"user","content":"hi"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rec := postAs(c.handleMessages, body)
			if rec.Code != http.StatusTooManyRequests {
				t.Fatalf("status = %d, body %s", rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Retry-After"); got != "25" {
				t.Errorf("Retry-After = %q, want 25", got)
			}
			var env struct {
				Type  string `json:"type"`
				Error struct {
					Type    string `json:"type"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatal(err)
			}
			if env.Type != "error" || env.Error.Type != "rate_limit_error" || !strings.Contains(env.Error.Message, "30 requests per minute") {
				t.Errorf("body = %+v", env)
			}
		})
	}
}

// A flood of refused requests logs once per tenant per window, and again in the next window.
func TestRateLimit_RefusalLogsOncePerTenantPerWindow(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	svc := NewService(allow(), buildTestRouter(nil), NewNopPricingCache(), nil, nil, logging.NewLoggerWithOutput(&buf))
	window := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	lines := func() int { return strings.Count(buf.String(), "request refused by the tenant request rate limit") }

	for i := range 50 {
		svc.logRateLimited(context.Background(), "acme", 5, window.Add(time.Duration(i)*time.Second))
	}
	if got := lines(); got != 1 {
		t.Fatalf("%d log lines for 50 refusals in one window, want 1", got)
	}
	svc.logRateLimited(context.Background(), "globex", 5, window)
	if got := lines(); got != 2 {
		t.Errorf("%d log lines after another tenant's refusal, want 2", got)
	}
	svc.logRateLimited(context.Background(), "acme", 5, window.Add(time.Minute))
	if got := lines(); got != 3 {
		t.Errorf("%d log lines after the next window, want 3", got)
	}
}

// The response layer adds no log line for a refusal: the service logs it once per window, and a retry flood
// must not write a warning per request on the gateway that is shedding load.
func TestRateLimit_ResponseLayerLogsNothing(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	lim := &stubLimiter{allow: false, retry: 25 * time.Second}
	svc, _, _ := rateLimitedService(t, fakeLimitSource{"tenant-1": rpm(30)}, lim)
	c := &Controller{svc: svc, logger: logging.NewLoggerWithOutput(&buf)}

	chat := `{"model":"anthropic/claude-sonnet-4-6","messages":[{"role":"user","content":"hi"}]}`
	messages := `{"model":"anthropic/claude-sonnet-4-6","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`
	for range 20 {
		if rec := postAs(c.handleChatCompletions, chat); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("chat status = %d", rec.Code)
		}
		if rec := postAs(c.handleMessages, messages); rec.Code != http.StatusTooManyRequests {
			t.Fatalf("messages status = %d", rec.Code)
		}
	}
	if buf.Len() != 0 {
		t.Errorf("the controller logged %d bytes for refused requests: %s", buf.Len(), buf.String())
	}
}
