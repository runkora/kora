package inferencegw

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/token"
)

func TestWorstCaseMicros(t *testing.T) {
	t.Parallel()
	// One micro-USD per input token, five per output token, 1.25 per cache write.
	pricing := resolvedPricing{inputCostPer1M: 1, outputCostPer1M: 5}
	tests := []struct {
		name       string
		bound      requestBound
		documented int64
		want       int64
		wantErr    error
	}{
		{"large output limit raises the hold", requestBound{bytes: 100, output: 10_000}, 0, 50_125, nil},
		{"missing limit uses the documented limit", requestBound{bytes: 100}, 400, 2_125, nil},
		{"no output limit is refused", requestBound{bytes: 100}, 0, 0, errCommitmentUnavailable},
		{"small request holds the maximum", requestBound{bytes: 100, output: 10}, 0, 1_000, nil},
		{"each choice reaches the documented limit", requestBound{bytes: 100, choices: 3}, 400, 6_125, nil},
		{"negative values count as absent", requestBound{bytes: 100, output: -5, choices: -2}, 400, 2_125, nil},
		{"a huge request saturates", requestBound{bytes: 100, output: math.MaxInt64, choices: 2}, 0, math.MaxInt64, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := worstCaseMicros(pricing, tc.bound, tc.documented, 1_000)
			if got != tc.want || !errors.Is(err, tc.wantErr) {
				t.Fatalf("got %d, %v; want %d, %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
	// Another target can document an output limit.
	if _, stop := retryDecision(errUnboundedOutput); stop {
		t.Error("a missing output limit stopped failover")
	}
}

// boundStub records the request bound each generation attempt was admitted with.
type boundStub struct {
	stubConnector
	bound *requestBound
}

func (s *boundStub) record(ctx context.Context) error {
	s.bound = ctx.Value(commitmentContextKey{}).(*admission).bound
	return errors.New("stub")
}

func (s *boundStub) ChatCompletion(ctx context.Context, _ openai.ChatCompletionNewParams) (*OpenAIResult, error) {
	return nil, s.record(ctx)
}

func (s *boundStub) AnthropicMessages(ctx context.Context, _ anthropic.MessageNewParams) (*anthropic.Message, error) {
	return nil, s.record(ctx)
}

func (s *boundStub) Responses(ctx context.Context, _ responses.ResponseNewParams) (*ResponsesResult, error) {
	return nil, s.record(ctx)
}

func TestHandlersAdmitTheRequestBound(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		body    string
		handle  func(*Controller) http.HandlerFunc
		output  int64
		choices int64
	}{
		{"messages", `{"model":"chat/m","max_tokens":7,"messages":[{"role":"user","content":"hi"}]}`, func(c *Controller) http.HandlerFunc { return c.handleMessages }, 7, 1},
		{"chat", `{"model":"chat/m","max_tokens":5,"max_completion_tokens":9,"n":3,"messages":[{"role":"user","content":"hi"}]}`, func(c *Controller) http.HandlerFunc { return c.handleChatCompletions }, 9, 3},
		{"responses", `{"model":"chat/m","max_output_tokens":11,"input":"hi"}`, func(c *Controller) http.HandlerFunc { return c.handleResponses }, 11, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			stub := &boundStub{}
			router := NewRoutingEngine(map[ProviderName]ProviderConnector{"cap": stub}, nil, nil)
			router.LoadVirtualCatalog(newTestSnap([]VirtualModel{{Family: "chat", Name: "m", Enabled: true, Strategy: VirtualStrategyPriority,
				Routes: []VirtualModelRoute{{Provider: "cap", ModelID: "m", Enabled: true, Priority: 1}}}}, nil))
			logger := logging.NewLoggerWithOutput(io.Discard)
			svc := NewService(allow(), router, NewStaticPricingCache(nil), newMockUsageRepo(), &mockSpendCounter{}, logger)
			svc.commitments = &commitmentLedger{}
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
			req = req.WithContext(token.WithClaims(req.Context(), testClaims("tenant-1")))
			tc.handle(&Controller{svc: svc, logger: logger})(httptest.NewRecorder(), req)
			if want := (requestBound{bytes: int64(len(tc.body)), output: tc.output, choices: tc.choices}); stub.bound == nil || *stub.bound != want {
				t.Fatalf("bound %+v, want %+v", stub.bound, want)
			}
		})
	}
}
