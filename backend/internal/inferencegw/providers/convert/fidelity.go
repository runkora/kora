package convert

import (
	"context"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/responses"

	"github.com/runkora/kora/backend/internal/inferencegw"
)

func loss(ctx context.Context, provider inferencegw.ProviderName, feature string, required bool) error {
	if inferencegw.AllowTranslationLoss(ctx, feature) && !required {
		return nil
	}
	return WrapTranslationError(provider, &TranslationError{TargetSpecific: true, Message: "cannot preserve " + feature + " on this route"})
}

func dropsTool(t responses.ToolUnionParam) bool {
	if t.OfNamespace == nil {
		return t.OfFunction == nil
	}
	for _, child := range t.OfNamespace.Tools {
		if child.OfFunction == nil {
			return true
		}
	}
	return false
}

// CheckResponses runs only on bridges. A native route can host its own tools.
func CheckResponses(ctx context.Context, provider inferencegw.ProviderName, p *responses.ResponseNewParams, messages bool) error {
	if err := checkResponseHistory(ctx, provider, p); err != nil {
		return err
	}
	for _, t := range p.Tools {
		if dropsTool(t) {
			if err := loss(ctx, provider, "hosted_tool", p.ToolChoice.OfToolChoiceMode.Value == "required"); err != nil {
				return err
			}
		}
	}
	if messages {
		if err := checkResponsesToMessages(ctx, provider, p); err != nil {
			return err
		}
	}
	if len(p.Include) > 0 {
		return loss(ctx, provider, "include", false)
	}
	return nil
}

// Messages cannot carry these Responses controls. Effort is never sent because some Claude models reject it.
// Dropping effort none loses nothing.
func checkResponsesToMessages(ctx context.Context, provider inferencegw.ProviderName, p *responses.ResponseNewParams) error {
	if p.Text.Format.OfJSONObject != nil {
		return loss(ctx, provider, "json_object", true)
	}
	if p.Store.Value {
		return loss(ctx, provider, "store", true)
	}
	if p.Reasoning.Effort != "" && p.Reasoning.Effort != "none" {
		if err := loss(ctx, provider, "reasoning_effort", false); err != nil {
			return err
		}
	}
	if p.PromptCacheKey.Valid() || p.PromptCacheRetention != "" {
		if err := loss(ctx, provider, "prompt_cache", false); err != nil {
			return err
		}
	}
	return nil
}

func CheckMessages(ctx context.Context, provider inferencegw.ProviderName, p *anthropic.MessageNewParams) error {
	if p.Thinking.OfEnabled != nil || p.Thinking.OfAdaptive != nil {
		if err := loss(ctx, provider, "thinking", false); err != nil {
			return err
		}
	}
	cache := messageCache(p)
	for _, m := range p.Messages {
		for _, b := range m.Content {
			if b.OfText != nil && b.OfText.CacheControl.Type != "" {
				cache = true
			}
			// A thinking block without a signature is a Chat bridge's own output.
			if b.OfThinking != nil && b.OfThinking.Signature != "" || b.OfRedactedThinking != nil {
				if err := loss(ctx, provider, "thinking_history", false); err != nil {
					return err
				}
			}
		}
	}
	if cache {
		return loss(ctx, provider, "cache_control", false)
	}
	return nil
}

func messageCache(p *anthropic.MessageNewParams) bool {
	cache := p.CacheControl.Type != ""
	for _, s := range p.System {
		cache = cache || s.CacheControl.Type != ""
	}
	for _, t := range p.Tools {
		cache = cache || t.OfTool != nil && t.OfTool.CacheControl.Type != ""
	}
	return cache
}

func disablesParallelTools(p *openai.ChatCompletionNewParams) bool {
	return p.ParallelToolCalls.Valid() && !p.ParallelToolCalls.Value && len(p.Tools) > 0
}

func CheckChat(ctx context.Context, provider inferencegw.ProviderName, p *openai.ChatCompletionNewParams, converse bool) error {
	if p.ResponseFormat.OfJSONObject != nil {
		return loss(ctx, provider, "json_object", true)
	}
	if converse && disablesParallelTools(p) {
		return loss(ctx, provider, "parallel_tool_calls", true)
	}
	if p.Store.Value {
		return loss(ctx, provider, "store", true)
	}
	if p.Logprobs.Value || p.TopLogprobs.Valid() {
		if err := loss(ctx, provider, "logprobs", false); err != nil {
			return err
		}
	}
	if err := CheckSampling(ctx, provider, p); err != nil {
		return err
	}
	if p.PromptCacheKey.Valid() || p.PromptCacheRetention != "" {
		if err := loss(ctx, provider, "prompt_cache", false); err != nil {
			return err
		}
	}
	// Messages and Converse never carry effort. Some Claude models reject it.
	// Dropping effort none loses nothing.
	if p.ReasoningEffort != "" && p.ReasoningEffort != "none" {
		return loss(ctx, provider, "reasoning_effort", false)
	}
	return nil
}

func checkResponseHistory(ctx context.Context, provider inferencegw.ProviderName, p *responses.ResponseNewParams) error {
	for i := range p.Input.OfInputItemList {
		item := &p.Input.OfInputItemList[i]
		switch {
		case item.OfMessage != nil, item.OfInputMessage != nil, item.OfOutputMessage != nil, item.OfFunctionCall != nil, item.OfFunctionCallOutput != nil:
			continue
		case item.OfReasoning != nil && SynthesisedReasoning(item.OfReasoning):
			continue
		case item.OfReasoning != nil:
			if err := loss(ctx, provider, "reasoning_history", false); err != nil {
				return err
			}
		default:
			return loss(ctx, provider, "unsupported_history", true)
		}
	}
	return nil
}

// CheckSampling covers controls absent from both Responses and Messages.
func CheckSampling(ctx context.Context, provider inferencegw.ProviderName, p *openai.ChatCompletionNewParams) error {
	if p.Seed.Valid() || p.FrequencyPenalty.Value != 0 || p.PresencePenalty.Value != 0 || len(p.LogitBias) > 0 {
		return loss(ctx, provider, "sampling", false)
	}
	return nil
}
