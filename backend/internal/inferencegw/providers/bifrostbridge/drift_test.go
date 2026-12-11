package bifrostbridge

import (
	"context"
	"strings"
	"testing"

	anthropicbf "github.com/maximhq/bifrost/core/providers/anthropic"
	"github.com/maximhq/bifrost/core/schemas"
)

// Pins bifrost behavior the bridge relies on; a bump that changes it must fail here.

func TestDrift_BillingStrip(t *testing.T) {
	_, body, _ := convert(t, requestMap(t), glmOptions)
	if strings.Contains(string(body), "x-anthropic-billing-header") {
		t.Errorf("the billing header reached the wire body: %s", body)
	}
}

// bifrost sends "summary":"detailed" for Claude Code, which Bedrock can answer
// with a 400. It does so only when the context says the caller is Claude Code,
// and the bridge never sets that.
func TestDrift_NoReasoningSummary(t *testing.T) {
	_, _, wire := convert(t, requestMap(t), glmOptions)
	if summary := asMap(t, wire["reasoning"])["summary"]; summary != nil {
		t.Errorf("reasoning.summary = %v, want null or absent", summary)
	}
}

// bifrost v1.16.0 has no case for the reasoning events that Kimi K3.1 sends.
// When a bump adds one, remove eventAliases.
func TestDrift_KimiReasoningEvents(t *testing.T) {
	ctx := schemas.NewBifrostContext(context.Background(), schemas.NoDeadline)
	defer ctx.Cancel()
	ctx.SetValue(schemas.BifrostContextKeyIntegrationType, integrationAnthropic)

	for _, raw := range []string{
		`{"type":"response.reasoning.delta","delta":"I","item_id":"rs_1","output_index":0,"content_index":0,"sequence_number":3}`,
		`{"type":"response.reasoning.done","text":"I","item_id":"rs_1","output_index":0,"content_index":0,"sequence_number":4}`,
	} {
		var r schemas.BifrostResponsesStreamResponse
		if err := schemas.Unmarshal([]byte(raw), &r); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if got := anthropicbf.ToAnthropicResponsesStreamResponse(ctx, &r); len(got) != 0 {
			t.Errorf("bifrost now handles %s (%d events): drop the rename rule in eventAliases", r.Type, len(got))
		}
	}
}

// The same bifrost version does handle the standard reasoning_text event that
// the bridge renames to.
func TestDrift_ReasoningTextDelta(t *testing.T) {
	events := stringFrames(cat([]string{created()}, reasoningText("a", "b"), []string{terminal("incomplete", "max_output_tokens", itemReasoning, usageJSON(1, 1, 0, 0))}))
	msg, _, err := runStream(t, glmOptions, events)
	if err != nil || len(msg.Content) != 1 || msg.Content[0].Thinking != "ab" {
		t.Errorf("thinking = %v, error %v, want ab", msg.Content, err)
	}
}

// The budget-to-effort bands depend on the ceiling bifrost reads from the
// capability record: 4096 by default, and a record MaxOutputTokens moves it so
// that a budget of 31999 becomes low. Hence the resolver sets none.
func TestDrift_EffortCeilingFollowsRecord(t *testing.T) {
	m := requestMap(t)
	m["thinking"] = map[string]any{"type": "enabled", "budget_tokens": 31999}

	useLookup(t, testLookup)
	_, _, wire := convert(t, m, glmOptions)
	if got := asMap(t, wire["reasoning"])["effort"]; got != effortHigh {
		t.Errorf("effort without MaxOutputTokens = %v, want high", got)
	}

	ceiling := 131072
	schemas.SetCapabilityResolver(func(schemas.ModelProvider, string) *schemas.ModelCapabilities {
		return &schemas.ModelCapabilities{MaxOutputTokens: &ceiling}
	})
	_, _, wire = convert(t, m, glmOptions)
	if got := asMap(t, wire["reasoning"])["effort"]; got != effortLow {
		t.Errorf("effort with MaxOutputTokens 131072 = %v, want low", got)
	}
}
