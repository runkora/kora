package bedrock

import (
	"context"
	"strings"

	openai "github.com/openai/openai-go/v3"

	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/responses"

	"github.com/runkora/kora/backend/internal/inferencegw"
	"github.com/runkora/kora/backend/internal/inferencegw/providers/bridge"
	"github.com/runkora/kora/backend/internal/inferencegw/providers/convert"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// stripMantleUnsupportedInputItems removes input item types that Mantle's
// Responses API doesn't accept. Mantle supports basic message types but
// rejects output-specific types (reasoning) and messages with empty content
// that OpenAI allows clients to include as stateless multi-turn context.
func stripMantleUnsupportedInputItems(params responses.ResponseNewParams) responses.ResponseNewParams {
	items := params.Input.OfInputItemList
	if len(items) == 0 {
		return params
	}
	filtered := make(responses.ResponseInputParam, 0, len(items))
	for _, item := range items {
		// Drop reasoning items only when they carry no actual content.
		// A real reasoning model (e.g. o3) produces items with a non-empty ID
		// and either a summary or encrypted_content — those are worth preserving.
		// Non-reasoning models (e.g. gpt-oss-120b) produce empty stubs that
		// Mantle rejects and that contain nothing useful anyway.
		if item.OfReasoning != nil {
			r := item.OfReasoning
			emptyReasoning := r.ID == "" && len(r.Summary) == 0 && !r.EncryptedContent.Valid()
			if emptyReasoning {
				continue
			}
		}
		omitEmptyItemID(item)
		// All type="message" items deserialize as OfMessage (first discriminator).
		// Mantle rejects messages with no content, so patch empty ones to use an
		// empty string rather than dropping them — this preserves the assistant
		// turn marker in conversation history, which matters for long agentic sessions.
		if item.OfMessage != nil {
			c := item.OfMessage.Content
			if param.IsOmitted(c.OfString) && len(c.OfInputItemContentList) == 0 {
				item.OfMessage.Content.OfString = param.NewOpt("")
			}
		}
		filtered = append(filtered, item)
	}
	params.Input.OfInputItemList = filtered
	return params
}

// omitEmptyItemID drops "id" from an item whose SDK type requires one the client omitted (Codex
// omits ids when store is false). Re-encoded as "id":"", Mantle rejects two such items as duplicates.
func omitEmptyItemID(item responses.ResponseInputItemUnionParam) {
	if id := item.GetID(); id == nil || *id != "" {
		return
	}
	if v := requiredIDVariant(item); v != nil {
		v.SetExtraFields(map[string]any{"id": param.Omit})
	}
}

// requiredIDVariant returns the item's variant when its SDK param type marks the id required.
func requiredIDVariant(item responses.ResponseInputItemUnionParam) interface{ SetExtraFields(map[string]any) } {
	switch {
	case item.OfFileSearchCall != nil:
		return item.OfFileSearchCall
	case item.OfComputerCall != nil:
		return item.OfComputerCall
	case item.OfWebSearchCall != nil:
		return item.OfWebSearchCall
	case item.OfReasoning != nil:
		return item.OfReasoning
	case item.OfImageGenerationCall != nil:
		return item.OfImageGenerationCall
	case item.OfCodeInterpreterCall != nil:
		return item.OfCodeInterpreterCall
	case item.OfLocalShellCall != nil:
		return item.OfLocalShellCall
	case item.OfLocalShellCallOutput != nil:
		return item.OfLocalShellCallOutput
	case item.OfMcpListTools != nil:
		return item.OfMcpListTools
	case item.OfMcpApprovalRequest != nil:
		return item.OfMcpApprovalRequest
	case item.OfMcpCall != nil:
		return item.OfMcpCall
	case item.OfItemReference != nil:
		return item.OfItemReference
	case item.OfProgram != nil:
		return item.OfProgram
	case item.OfProgramOutput != nil:
		return item.OfProgramOutput
	}
	return nil
}

// Runtime requires the complete inference profile ID. Mantle uses bare IDs.
func (c *Connector) responseClient(p responses.ResponseNewParams) (*openai.Client, responses.ResponseNewParams) {
	switch c.dispatchBackend(p.Model) {
	case backendMantleOpenAIV1:
		if strings.HasPrefix(p.Model, "global.") {
			return c.openaiClient, p
		}
		return c.mantleOpenAIV1Client, stripMantleUnsupportedInputItems(withMantleModelID(p))
	case backendMantle:
		if id := mantleModelID(p.Model); id == "openai.gpt-oss-20b" || id == "openai.gpt-oss-120b" {
			return c.mantleClient, stripMantleUnsupportedInputItems(withMantleModelID(p))
		}
	}
	return nil, p
}

func (c *Connector) Responses(ctx context.Context, params responses.ResponseNewParams) (*inferencegw.ResponsesResult, error) {
	if isAnthropicModel(params.Model) {
		return bridge.NewAnthropicResponsesBridge(c.messageService(params.Model), c.Name(), c.logger).Execute(ctx, params)
	}
	client, p := c.responseClient(params)
	if client == nil {
		return bridge.ResponsesViaChat(ctx, c, params)
	}
	r, err := client.Responses.New(ctx, p)
	if err != nil {
		return nil, convert.MapOpenAIError(c.Name(), err)
	}
	return &inferencegw.ResponsesResult{Response: r}, nil
}

func (c *Connector) ResponsesStream(ctx context.Context, params responses.ResponseNewParams) (<-chan inferencegw.ResponsesStreamResult, error) {
	if isAnthropicModel(params.Model) {
		return bridge.NewAnthropicResponsesBridge(c.messageService(params.Model), c.Name(), c.logger).ExecuteStream(ctx, params)
	}
	client, p := c.responseClient(params)
	if client == nil {
		return bridge.ResponsesStreamViaChat(ctx, c, params)
	}
	stream := client.Responses.NewStreaming(ctx, p)
	ch := make(chan inferencegw.ResponsesStreamResult, 32)
	go func() {
		defer close(ch)
		defer stream.Close()
		for stream.Next() {
			ch <- inferencegw.ResponsesStreamResult{Event: stream.Current()}
		}
		if err := stream.Err(); err != nil {
			c.logger.Error(ctx, "bedrock: responsesStream error",
				logging.Field{Key: "error", Value: err.Error()},
			)
			ch <- inferencegw.ResponsesStreamResult{Err: convert.MapOpenAIError(inferencegw.ProviderBedrock, err)}
		}
	}()
	return ch, nil
}

// withMantleModelID returns params with the model rewritten to Mantle's bare ID.
func withMantleModelID(params responses.ResponseNewParams) responses.ResponseNewParams {
	params.Model = mantleModelID(params.Model)
	return params
}
