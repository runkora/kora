package bifrostbridge

import (
	"crypto/sha256"
	"encoding/hex"

	openaibf "github.com/maximhq/bifrost/core/providers/openai"
	"github.com/maximhq/bifrost/core/schemas"
)

// replayThinking sends earlier thinking back as reasoning items. The k-th run of
// assistant items takes the k-th assistant message's thinking; on a count
// mismatch (e.g. a thinking-only message) replay is skipped.
func (c *Conversion) replayThinking(oai *openaibf.OpenAIResponsesRequest) {
	if !c.opt.ReplayThinking {
		return
	}
	items := oai.Input.OpenAIResponsesRequestInputArray
	starts := runStarts(items)
	if len(starts) != len(c.thoughts) {
		return
	}
	out := make([]schemas.ResponsesMessage, 0, len(items))
	prev := 0
	for k, start := range starts {
		out = append(out, items[prev:start]...)
		for _, text := range c.thoughts[k] {
			out = append(out, reasoningItem(text))
		}
		prev = start
	}
	out = append(out, items[prev:]...)
	oai.Input.OpenAIResponsesRequestInputArray = out
}

func runStarts(items []schemas.ResponsesMessage) []int {
	var starts []int
	inRun := false
	for i := range items {
		assistant := isAssistantItem(&items[i])
		if assistant && !inRun {
			starts = append(starts, i)
		}
		inRun = assistant
	}
	return starts
}

func isAssistantItem(item *schemas.ResponsesMessage) bool {
	if hasType(item, schemas.ResponsesMessageTypeFunctionCall) || hasType(item, schemas.ResponsesMessageTypeReasoning) {
		return true
	}
	isMessage := item.Type == nil || hasType(item, schemas.ResponsesMessageTypeMessage)
	return isMessage && item.Role != nil && *item.Role == schemas.ResponsesInputMessageRoleAssistant
}

// reasoningItem derives its id from the text, so equal history gives equal
// bytes and the prompt prefix stays cacheable.
func reasoningItem(text string) schemas.ResponsesMessage {
	sum := sha256.Sum256([]byte(text))
	id := "rs_" + hex.EncodeToString(sum[:16])
	itemType := schemas.ResponsesMessageTypeReasoning
	return schemas.ResponsesMessage{
		ID:   &id,
		Type: &itemType,
		Content: &schemas.ResponsesMessageContent{
			ContentBlocks: []schemas.ResponsesMessageContentBlock{{
				Type: schemas.ResponsesOutputMessageContentTypeReasoning,
				Text: &text,
			}},
		},
		ResponsesReasoning: &schemas.ResponsesReasoning{Summary: []schemas.ResponsesReasoningSummary{}},
	}
}
