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

// CheckResponses runs only on bridges. A native route can host its own tools.
func CheckResponses(ctx context.Context, provider inferencegw.ProviderName, p *responses.ResponseNewParams, messages bool) error {
	for _, t := range p.Tools {
		if t.OfFunction == nil && t.OfNamespace == nil {
			if err := loss(ctx, provider, "hosted_tool", p.ToolChoice.OfToolChoiceMode.Value == "required"); err != nil {
				return err
			}
		}
	}
	if p.Store.Value && messages {
		return loss(ctx, provider, "store", true)
	}
	if len(p.Include) > 0 {
		if err := loss(ctx, provider, "include", false); err != nil {
			return err
		}
	}
	if messages && (p.PromptCacheKey.Valid() || p.PromptCacheRetention != "") {
		return loss(ctx, provider, "prompt_cache", false)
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
			if b.OfThinking != nil || b.OfRedactedThinking != nil {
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

func CheckChat(ctx context.Context, provider inferencegw.ProviderName, p *openai.ChatCompletionNewParams, converse bool) error {
	if p.Store.Value {
		return loss(ctx, provider, "store", true)
	}
	if p.Logprobs.Value || p.TopLogprobs.Valid() {
		if err := loss(ctx, provider, "logprobs", false); err != nil {
			return err
		}
	}
	if p.Seed.Valid() || p.FrequencyPenalty.Valid() || p.PresencePenalty.Valid() || len(p.LogitBias) > 0 {
		if err := loss(ctx, provider, "sampling", false); err != nil {
			return err
		}
	}
	if p.PromptCacheKey.Valid() || p.PromptCacheRetention != "" {
		if err := loss(ctx, provider, "prompt_cache", false); err != nil {
			return err
		}
	}
	if converse && p.ReasoningEffort != "" {
		return loss(ctx, provider, "reasoning_effort", false)
	}
	return nil
}
