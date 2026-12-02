package bifrostbridge

import (
	"slices"

	openaibf "github.com/maximhq/bifrost/core/providers/openai"
	"github.com/maximhq/bifrost/core/schemas"
)

// applyRules fixes what Bedrock needs and bifrost does not do, on the
// Responses request bifrost built. The store=false context key is set in Open.
func (c *Conversion) applyRules(oai *openaibf.OpenAIResponsesRequest) {
	c.setEffort(oai)
	c.capOutput(oai)
	cleanItems(oai.Input.OpenAIResponsesRequestInputArray)
	c.dropNonFunctionTools(oai)
	c.setCacheFields(oai)
	c.replayThinking(oai)
}

// setEffort: the models reject "none" and "minimal", so those become "low".
func (c *Conversion) setEffort(oai *openaibf.OpenAIResponsesRequest) {
	def := c.opt.DefaultEffort
	if def == "" {
		def = effortHigh
	}
	r := oai.Reasoning
	switch {
	case r == nil:
		oai.Reasoning = &schemas.ResponsesParametersReasoning{Effort: new(def)}
	case r.Effort == nil:
		r.Effort = new(def)
	case *r.Effort == effortNone || *r.Effort == effortMinimal:
		r.Effort = new(effortLow)
	}
}

func (c *Conversion) capOutput(oai *openaibf.OpenAIResponsesRequest) {
	limit := c.opt.MaxOutputTokens
	if limit > 0 && oai.MaxOutputTokens != nil && *oai.MaxOutputTokens > limit {
		oai.MaxOutputTokens = new(limit)
	}
}

// cleanItems strips the item ids and "incomplete" status bifrost invents; with
// store false Bedrock keeps no item to refer to. A reasoning item keeps its id,
// which the Responses schema requires.
func cleanItems(items []schemas.ResponsesMessage) {
	for i := range items {
		item := &items[i]
		if !hasType(item, schemas.ResponsesMessageTypeReasoning) {
			item.ID = nil
		}
		if hasType(item, schemas.ResponsesMessageTypeFunctionCallOutput) {
			item.Status = nil
		}
	}
}

func hasType(item *schemas.ResponsesMessage, t schemas.ResponsesMessageType) bool {
	return item.Type != nil && *item.Type == t
}

// dropNonFunctionTools: bedrock-runtime has no server-side tools, but bifrost
// forwards web_search.
func (c *Conversion) dropNonFunctionTools(oai *openaibf.OpenAIResponsesRequest) {
	oai.Tools = slices.DeleteFunc(oai.Tools, func(t schemas.ResponsesTool) bool {
		if t.Type == schemas.ResponsesToolTypeFunction {
			return false
		}
		c.Dropped = append(c.Dropped, toolLabel(t))
		return true
	})
	if len(oai.Tools) == 0 {
		oai.ToolChoice = nil
	}
}

func toolLabel(t schemas.ResponsesTool) string {
	if t.Name != nil {
		return *t.Name
	}
	return string(t.Type)
}

// setCacheFields clears user and prompt_cache_key: Claude Code's user id
// identifies a device and account and must not reach AWS, but bifrost copies it
// into both. The derived key, if any, is set instead.
func (c *Conversion) setCacheFields(oai *openaibf.OpenAIResponsesRequest) {
	oai.User = nil
	oai.PromptCacheKey = nil
	if c.opt.CacheKey != "" {
		oai.PromptCacheKey = new(c.opt.CacheKey)
	}
	oai.PromptCacheOptions = nil
	if c.opt.ExplicitCache {
		oai.PromptCacheOptions = &schemas.PromptCacheOptions{Mode: new(cacheModeExplicit)}
	}
}
