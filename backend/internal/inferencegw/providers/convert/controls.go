package convert

import (
	"strings"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/responses"
)

// Both OpenAI APIs express parallelism positively. Messages puts its inverse
// inside tool_choice, including when no explicit tool was selected.
func messageControls(p *anthropic.MessageNewParams, parallel param.Opt[bool], effort string, schema map[string]any) {
	if schema != nil {
		p.OutputConfig.Format.Schema = schema
	}
	switch effort {
	case "low", "medium", "high", "xhigh":
		p.OutputConfig.Effort = anthropic.OutputConfigEffort(effort)
	case "minimal":
		p.OutputConfig.Effort = "low"
	}
	if !parallel.Valid() || len(p.Tools) == 0 || p.ToolChoice.OfNone != nil {
		return
	}
	disable := anthropic.Bool(!parallel.Value)
	switch {
	case p.ToolChoice.OfAny != nil:
		p.ToolChoice.OfAny.DisableParallelToolUse = disable
	case p.ToolChoice.OfTool != nil:
		p.ToolChoice.OfTool.DisableParallelToolUse = disable
	default:
		p.ToolChoice.OfAuto = &anthropic.ToolChoiceAutoParam{DisableParallelToolUse: disable}
	}
}

func strictTool(t anthropic.ToolUnionParam, strict param.Opt[bool]) anthropic.ToolUnionParam {
	if strict.Valid() {
		t.OfTool.Strict = anthropic.Bool(strict.Value)
	}
	return t
}

// Validate before dispatch. Replacing a malformed call with {} can change the
// meaning of its result in the next model turn.
func validateHistory(params *openai.ChatCompletionNewParams) error {
	if params.N.Value > 1 || params.ToolChoice.OfAllowedTools != nil || params.ToolChoice.OfCustomToolChoice != nil || len(params.Functions) > 0 {
		return &TranslationError{TargetSpecific: true, Message: "unsupported choice or legacy function"}
	}

	pending := PendingCalls{}
	for _, m := range params.Messages {
		switch {
		case m.OfUser != nil:
			for _, p := range m.OfUser.Content.OfArrayOfContentParts {
				if p.OfText == nil && p.OfImageURL == nil {
					return &TranslationError{TargetSpecific: true, Message: "unsupported user content"}
				}
			}
		case m.OfAssistant != nil:
			if err := validateAssistant(m, pending); err != nil {
				return err
			}
		case m.OfTool != nil:
			if err := pending.Resolve(m.OfTool.ToolCallID); err != nil {
				return err
			}
		case m.OfFunction != nil:
			return &TranslationError{Message: "use tool_calls for function history"}
		}
	}
	return pending.Complete()
}

func validateResponses(p *responses.ResponseNewParams) error {
	if p.Background.Value || !param.IsOmitted(p.Conversation) || p.Prompt.ID != "" {
		return &TranslationError{TargetSpecific: true, Message: "stateful Responses features require a native Responses route"}
	}
	if !param.IsOmitted(p.ToolChoice) && p.ToolChoice.OfFunctionTool == nil && !p.ToolChoice.OfToolChoiceMode.Valid() {
		return &TranslationError{TargetSpecific: true, Message: "requested tool choice requires a native Responses route"}
	}
	return validateResponseItems(p.Input.OfInputItemList)
}

func outputHistory(m *responses.ResponseOutputMessageParam) string {
	var b strings.Builder
	for _, p := range m.Content {
		if p.OfOutputText != nil {
			b.WriteString(p.OfOutputText.Text)
		}
		if p.OfRefusal != nil {
			b.WriteString(p.OfRefusal.Refusal)
		}
	}
	return b.String()
}

func messageToolResult(f *responses.ResponseInputItemFunctionCallOutputParam) (anthropic.ContentBlockParamUnion, error) {
	if f.Output.OfString.Valid() {
		return anthropic.NewToolResultBlock(f.CallID.Value, f.Output.OfString.Value, false), nil
	}
	result := &anthropic.ToolResultBlockParam{ToolUseID: f.CallID.Value}
	for _, part := range f.Output.OfResponseFunctionCallOutputItemArray {
		var content anthropic.ToolResultBlockParamContentUnion
		switch {
		case part.OfInputText != nil:
			content.OfText = &anthropic.TextBlockParam{Text: part.OfInputText.Text}
		case part.OfInputImage != nil && part.OfInputImage.ImageURL.Valid():
			content.OfImage = imageURLToAnthropicBlock(part.OfInputImage.ImageURL.Value).OfImage
		default:
			return anthropic.ContentBlockParamUnion{}, &TranslationError{Message: "unsupported tool result content"}
		}
		result.Content = append(result.Content, content)
	}
	if len(result.Content) == 0 {
		return anthropic.ContentBlockParamUnion{}, &TranslationError{Message: "missing tool result content"}
	}
	return anthropic.ContentBlockParamUnion{OfToolResult: result}, nil
}

func validateAssistant(m openai.ChatCompletionMessageParamUnion, pending PendingCalls) error {
	if f := m.GetFunctionCall(); f != nil && !param.IsOmitted(*f) {
		return &TranslationError{Message: "use tool_calls for function history"}
	}
	for _, tc := range m.OfAssistant.ToolCalls {
		if tc.OfFunction == nil {
			return &TranslationError{Message: "unsupported tool call"}
		}
		f := tc.OfFunction
		if err := pending.Add(f.ID, f.Function.Name, f.Function.Arguments); err != nil {
			return err
		}
	}
	return nil
}
