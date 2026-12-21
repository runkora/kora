package inferencegw

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"
)

// ─── drainOpenAIStream ───────────────────────────────────────────────────────

func TestDrainOpenAIStream_CompletesNormally(t *testing.T) {
	t.Parallel()
	upstream := make(chan OpenAIStreamResult, 2)
	out := make(chan OpenAIStreamResult, 2)

	upstream <- OpenAIStreamResult{Chunk: &openai.ChatCompletionChunk{}}
	upstream <- OpenAIStreamResult{Chunk: &openai.ChatCompletionChunk{Choices: []openai.ChatCompletionChunkChoice{{FinishReason: "stop"}}}}
	close(upstream)

	_, _, _, _, _, err := drainOpenAIStream(context.Background(), upstream, out)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("expected 2 forwarded chunks, got %d", len(out))
	}
}

func TestDrainOpenAIStream_PropagatesUpstreamError(t *testing.T) {
	t.Parallel()
	upstream := make(chan OpenAIStreamResult, 1)
	out := make(chan OpenAIStreamResult, 1)

	sentinel := errors.New("provider boom")
	upstream <- OpenAIStreamResult{Err: sentinel}
	close(upstream)

	_, _, _, _, _, err := drainOpenAIStream(context.Background(), upstream, out)
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected upstream error, got %v", err)
	}
}

func TestDrainOpenAIStream_ClientDisconnect(t *testing.T) {
	t.Parallel()
	upstream := make(chan OpenAIStreamResult) // unbuffered, never closes
	out := make(chan OpenAIStreamResult, 1)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel before drain starts — outer select fires immediately

	_, _, _, _, _, err := drainOpenAIStream(ctx, upstream, out)
	if !errors.Is(err, errClientDisconnected) {
		t.Fatalf("expected errClientDisconnected, got %v", err)
	}
}

// ─── drainAnthropicStream ────────────────────────────────────────────────────

func TestDrainAnthropicStream_CompletesNormally(t *testing.T) {
	t.Parallel()
	upstream := make(chan AnthropicStreamEvent, 2)
	out := make(chan AnthropicStreamEvent, 2)

	upstream <- AnthropicStreamEvent{}
	upstream <- AnthropicStreamEvent{Event: anthropic.MessageStreamEventUnion{Type: "message_stop"}}
	close(upstream)

	_, err := drainAnthropicStream(context.Background(), upstream, out)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("expected 2 forwarded events, got %d", len(out))
	}
}

func TestDrainAnthropicStream_PropagatesUpstreamError(t *testing.T) {
	t.Parallel()
	upstream := make(chan AnthropicStreamEvent, 1)
	out := make(chan AnthropicStreamEvent, 1)

	sentinel := errors.New("provider boom")
	upstream <- AnthropicStreamEvent{Err: sentinel}
	close(upstream)

	_, err := drainAnthropicStream(context.Background(), upstream, out)
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected upstream error, got %v", err)
	}
}

func TestDrainAnthropicStream_ClientDisconnect(t *testing.T) {
	t.Parallel()
	upstream := make(chan AnthropicStreamEvent) // unbuffered, never closes
	out := make(chan AnthropicStreamEvent, 1)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel before drain starts — outer select fires immediately

	_, err := drainAnthropicStream(ctx, upstream, out)
	if !errors.Is(err, errClientDisconnected) {
		t.Fatalf("expected errClientDisconnected, got %v", err)
	}
}

// ─── drainOpenAIStream cache token extraction ────────────────────────────────

func TestDrainOpenAIStream_ExtractsCacheReadTokens(t *testing.T) {
	t.Parallel()
	upstream := make(chan OpenAIStreamResult, 2)
	out := make(chan OpenAIStreamResult, 2)

	// Providers that support prompt caching send cached tokens in the usage chunk.
	// Use two chunks to verify additive accumulation across chunks.
	upstream <- OpenAIStreamResult{Chunk: &openai.ChatCompletionChunk{
		Choices: []openai.ChatCompletionChunkChoice{{FinishReason: "stop"}}, Usage: openai.CompletionUsage{
			PromptTokens:        100,
			PromptTokensDetails: openai.CompletionUsagePromptTokensDetails{CachedTokens: 40},
		},
	}}
	upstream <- OpenAIStreamResult{Chunk: &openai.ChatCompletionChunk{
		Usage: openai.CompletionUsage{
			PromptTokensDetails: openai.CompletionUsagePromptTokensDetails{CachedTokens: 10},
		},
	}}
	close(upstream)

	_, _, _, cacheRead, _, err := drainOpenAIStream(context.Background(), upstream, out)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cacheRead != 50 {
		t.Errorf("cacheReadTokens = %d, want 50 (40+10 from two chunks)", cacheRead)
	}
}

func TestDrainOpenAIStream_ExtractsCacheCreationTokens(t *testing.T) {
	t.Parallel()
	upstream := make(chan OpenAIStreamResult, 2)
	out := make(chan OpenAIStreamResult, 2)

	// CacheCreationTokens travels as a side-channel on OpenAIStreamResult (not in
	// the OpenAI chunk wire format). Use two results to verify additive accumulation.
	upstream <- OpenAIStreamResult{
		Chunk:               &openai.ChatCompletionChunk{},
		CacheCreationTokens: 60,
	}
	upstream <- OpenAIStreamResult{
		Chunk:               &openai.ChatCompletionChunk{Choices: []openai.ChatCompletionChunkChoice{{FinishReason: "stop"}}},
		CacheCreationTokens: 15,
	}
	close(upstream)

	_, _, _, _, cacheCreation, err := drainOpenAIStream(context.Background(), upstream, out)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cacheCreation != 75 {
		t.Errorf("cacheCreationTokens = %d, want 75 (60+15 from two results)", cacheCreation)
	}
}

// ─── drainResponsesStream ────────────────────────────────────────────────────

func TestDrainResponsesStream_CompletesNormally(t *testing.T) {
	t.Parallel()
	upstream := make(chan ResponsesStreamResult, 3)
	out := make(chan ResponsesStreamResult, 3)

	upstream <- ResponsesStreamResult{Event: responses.ResponseStreamEventUnion{Type: "response.created"}}
	upstream <- ResponsesStreamResult{Event: responses.ResponseStreamEventUnion{Type: "response.output_text.delta"}}
	upstream <- ResponsesStreamResult{Event: responses.ResponseStreamEventUnion{
		Type: "response.completed",
		Response: responses.Response{
			Usage: responses.ResponseUsage{InputTokens: 10, OutputTokens: 4, TotalTokens: 14},
		},
	}}
	close(upstream)

	inputTokens, outputTokens, _, _, err := drainResponsesStream(context.Background(), upstream, out)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if inputTokens != 10 {
		t.Errorf("inputTokens = %d, want 10", inputTokens)
	}
	if outputTokens != 4 {
		t.Errorf("outputTokens = %d, want 4", outputTokens)
	}
	if len(out) != 3 {
		t.Errorf("forwarded %d events, want 3", len(out))
	}
}

func TestDrainResponsesStream_ExtractsCacheReadTokens(t *testing.T) {
	t.Parallel()
	upstream := make(chan ResponsesStreamResult, 1)
	out := make(chan ResponsesStreamResult, 1)

	upstream <- ResponsesStreamResult{Event: responses.ResponseStreamEventUnion{
		Type: "response.completed",
		Response: responses.Response{
			Usage: responses.ResponseUsage{
				InputTokens:  100,
				OutputTokens: 20,
				InputTokensDetails: responses.ResponseUsageInputTokensDetails{
					CachedTokens: 35,
				},
			},
		},
	}}
	close(upstream)

	_, _, cacheRead, _, err := drainResponsesStream(context.Background(), upstream, out)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cacheRead != 35 {
		t.Errorf("cacheReadTokens = %d, want 35", cacheRead)
	}
}

func TestDrainResponsesStream_IncompleteExtractsTokens(t *testing.T) {
	t.Parallel()
	upstream := make(chan ResponsesStreamResult, 1)
	out := make(chan ResponsesStreamResult, 1)

	// response.incomplete is the terminal event when the model hits max_output_tokens
	// via a native provider (Azure, Vertex, Mantle). It carries the same Usage
	// structure as response.completed and must be billed correctly.
	upstream <- ResponsesStreamResult{Event: responses.ResponseStreamEventUnion{
		Type: "response.incomplete",
		Response: responses.Response{
			Usage: responses.ResponseUsage{
				InputTokens:  80,
				OutputTokens: 40,
			},
		},
	}}
	close(upstream)

	inputTokens, outputTokens, _, _, err := drainResponsesStream(context.Background(), upstream, out)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if inputTokens != 80 {
		t.Errorf("inputTokens = %d, want 80", inputTokens)
	}
	if outputTokens != 40 {
		t.Errorf("outputTokens = %d, want 40", outputTokens)
	}
}

func TestDrainResponsesStream_PropagatesUpstreamError(t *testing.T) {
	t.Parallel()
	upstream := make(chan ResponsesStreamResult, 1)
	out := make(chan ResponsesStreamResult, 1)

	sentinel := errors.New("provider error")
	upstream <- ResponsesStreamResult{Err: sentinel}
	close(upstream)

	_, _, _, _, err := drainResponsesStream(context.Background(), upstream, out)
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected upstream error, got %v", err)
	}
}

func TestDrainResponsesStream_ResponseFailed(t *testing.T) {
	t.Parallel()
	upstream := make(chan ResponsesStreamResult, 1)
	out := make(chan ResponsesStreamResult, 2)

	// A failed response still reports the usage the provider charged.
	upstream <- ResponsesStreamResult{Event: responses.ResponseStreamEventUnion{Type: "response.failed",
		Response: responses.Response{Usage: responses.ResponseUsage{InputTokens: 80, OutputTokens: 5}}}}
	close(upstream)

	in, outTokens, _, _, err := drainResponsesStream(context.Background(), upstream, out)
	if !errors.Is(err, ErrProviderError) || in != 80 || outTokens != 5 {
		t.Fatalf("got %d/%d tokens, %v; want 80/5 and ErrProviderError", in, outTokens, err)
	}
}

func TestDrainResponsesStream_ClientDisconnect(t *testing.T) {
	t.Parallel()
	upstream := make(chan ResponsesStreamResult) // unbuffered, never closes
	out := make(chan ResponsesStreamResult, 1)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, _, _, _, err := drainResponsesStream(ctx, upstream, out)
	if !errors.Is(err, errClientDisconnected) {
		t.Fatalf("expected errClientDisconnected, got %v", err)
	}
}

// TestDrainResponsesStream_ProviderErrorKeepsCode checks that the error the
// usage record is written from still carries the provider's error code.
func TestDrainResponsesStream_ProviderErrorKeepsCode(t *testing.T) {
	t.Parallel()

	upstream := make(chan ResponsesStreamResult, 1)
	upstream <- ResponsesStreamResult{Err: &ConnectorError{Provider: ProviderBedrock, Code: "UNAUTHORIZED"}}
	close(upstream)
	out := make(chan ResponsesStreamResult, 4)

	_, _, _, _, err := drainResponsesStream(context.Background(), upstream, out)
	if got := extractErrorCode(err); got != "UNAUTHORIZED" {
		t.Errorf("extractErrorCode = %q, want UNAUTHORIZED", got)
	}
}

func TestDrainsRejectPrematureEOF(t *testing.T) {
	chat := make(chan OpenAIStreamResult)
	messages := make(chan AnthropicStreamEvent)
	res := make(chan ResponsesStreamResult)
	close(chat)
	close(messages)
	close(res)
	chatOut := make(chan OpenAIStreamResult, 1)
	msgOut := make(chan AnthropicStreamEvent, 1)
	resOut := make(chan ResponsesStreamResult, 1)
	_, _, _, _, _, a := drainOpenAIStream(t.Context(), chat, chatOut)
	_, b := drainAnthropicStream(t.Context(), messages, msgOut)
	_, _, _, _, c := drainResponsesStream(t.Context(), res, resOut)
	if len(chatOut) != 1 || len(msgOut) != 1 || len(resOut) != 1 {
		t.Fatal("expected a terminal error on all streams")
	}
	for _, err := range []error{a, b, c, (<-chatOut).Err, (<-msgOut).Err, (<-resOut).Err} {
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("unexpected terminal error: %v", err)
		}
	}
}

func TestMessagesUsageDelta(t *testing.T) {
	u := anthropic.Usage{InputTokens: 12, CacheReadInputTokens: 8, CacheCreationInputTokens: 5}
	var d anthropic.MessageDeltaUsage
	if err := json.Unmarshal([]byte(`{"input_tokens":0,"cache_read_input_tokens":20,"output_tokens":4}`), &d); err != nil {
		t.Fatal(err)
	}
	MergeMessageUsage(&u, d)
	if u.InputTokens != 0 || u.CacheReadInputTokens != 20 || u.CacheCreationInputTokens != 5 || u.OutputTokens != 4 {
		t.Fatalf("incorrect usage: %+v", u)
	}
}
