package inferencegw

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"

	"github.com/runkora/kora/backend/internal/platform/logging"
	"github.com/runkora/kora/backend/internal/platform/token"
)

// partialStub starts a message, then loses the upstream before it ends.
// With open set, the upstream instead stays open after the first event.
type partialStub struct {
	stubConnector
	open chan AnthropicStreamEvent
}

func (s partialStub) AnthropicMessagesStream(context.Context, anthropic.MessageNewParams) (<-chan AnthropicStreamEvent, error) {
	start := AnthropicStreamEvent{Event: anthropic.MessageStreamEventUnion{Type: "message_start", Message: anthropic.Message{Usage: anthropic.Usage{InputTokens: 1000}}}}
	if s.open != nil {
		s.open <- start
		return s.open, nil
	}
	ch := make(chan AnthropicStreamEvent, 2)
	ch <- start
	ch <- AnthropicStreamEvent{Err: errors.New("upstream reset")}
	close(ch)
	return ch, nil
}

// streamPartial runs one Messages stream through conn and returns its usage record.
// With disconnect set, the client goes away after the first event.
func streamPartial(t *testing.T, conn ProviderConnector, disconnect bool) InferenceUsageRecord {
	t.Helper()
	router := NewRoutingEngine(map[ProviderName]ProviderConnector{"cap": conn}, nil, nil)
	router.LoadVirtualCatalog(newTestSnap([]VirtualModel{{Family: "chat", Name: "m", Enabled: true, Strategy: VirtualStrategyPriority,
		Routes: []VirtualModelRoute{{Provider: "cap", ModelID: "m", Enabled: true, Priority: 1}}}}, nil))
	repo := newMockUsageRepo()
	pricing := NewStaticPricingCache([]ModelPricing{{Provider: "cap", ModelID: "m", InputCostPerMillion: 1}})
	svc := NewService(allow(), router, pricing, repo, &mockSpendCounter{}, logging.NewLoggerWithOutput(io.Discard))

	ctx, cancel := context.WithCancel(token.WithClaims(t.Context(), testClaims("tenant-1")))
	defer cancel()
	events, err := svc.AnthropicMessagesStream(ctx, anthropic.MessageNewParams{Model: "chat/m", MaxTokens: 10})
	if err != nil {
		t.Fatal(err)
	}
	if disconnect {
		<-events
		cancel()
	}
	for range events {
	}
	repo.mu.Lock()
	defer repo.mu.Unlock()
	if len(repo.records) != 1 {
		t.Fatalf("records = %d, want 1", len(repo.records))
	}
	return repo.records[0]
}

func TestPartialStreamRecordsObservedUsage(t *testing.T) {
	t.Parallel()
	if rec := streamPartial(t, &partialStub{}, false); rec.Status != UsageStatusProviderError || rec.PromptTokens != 1000 || rec.EstimatedCostUSD != 0.001 {
		t.Fatalf("record = %s, %d tokens, $%v", rec.Status, rec.PromptTokens, rec.EstimatedCostUSD)
	}
}

func TestDisconnectedStreamRecordsObservedUsage(t *testing.T) {
	t.Parallel()
	open := make(chan AnthropicStreamEvent, 1)
	t.Cleanup(func() { close(open) })
	rec := streamPartial(t, &partialStub{open: open}, true)
	if rec.Status != UsageStatusCanceled || rec.ErrorCode == nil || *rec.ErrorCode != "CLIENT_DISCONNECTED" || rec.PromptTokens != 1000 || rec.EstimatedCostUSD != 0.001 {
		t.Fatalf("record = %s, %v, %d tokens, $%v", rec.Status, rec.ErrorCode, rec.PromptTokens, rec.EstimatedCostUSD)
	}
}
