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
type partialStub struct{ stubConnector }

func (partialStub) AnthropicMessagesStream(context.Context, anthropic.MessageNewParams) (<-chan AnthropicStreamEvent, error) {
	ch := make(chan AnthropicStreamEvent, 2)
	ch <- AnthropicStreamEvent{Event: anthropic.MessageStreamEventUnion{Type: "message_start", Message: anthropic.Message{Usage: anthropic.Usage{InputTokens: 1000}}}}
	ch <- AnthropicStreamEvent{Err: errors.New("upstream reset")}
	close(ch)
	return ch, nil
}

func TestPartialStreamRecordsObservedUsage(t *testing.T) {
	t.Parallel()
	router := NewRoutingEngine(map[ProviderName]ProviderConnector{"cap": &partialStub{}}, nil, nil)
	router.LoadVirtualCatalog(newTestSnap([]VirtualModel{{Family: "chat", Name: "m", Enabled: true, Strategy: VirtualStrategyPriority,
		Routes: []VirtualModelRoute{{Provider: "cap", ModelID: "m", Enabled: true, Priority: 1}}}}, nil))
	repo := newMockUsageRepo()
	pricing := NewStaticPricingCache([]ModelPricing{{Provider: "cap", ModelID: "m", InputCostPerMillion: 1}})
	svc := NewService(allow(), router, pricing, repo, &mockSpendCounter{}, logging.NewLoggerWithOutput(io.Discard))

	events, err := svc.AnthropicMessagesStream(token.WithClaims(t.Context(), testClaims("tenant-1")), anthropic.MessageNewParams{Model: "chat/m", MaxTokens: 10})
	if err != nil {
		t.Fatal(err)
	}
	for range events {
	}
	repo.mu.Lock()
	defer repo.mu.Unlock()
	if len(repo.records) != 1 {
		t.Fatalf("records = %d, want 1", len(repo.records))
	}
	if rec := repo.records[0]; rec.Status != UsageStatusProviderError || rec.PromptTokens != 1000 || rec.EstimatedCostUSD != 0.001 {
		t.Fatalf("record = %s, %d tokens, $%v", rec.Status, rec.PromptTokens, rec.EstimatedCostUSD)
	}
}
