package bridge

import (
	"context"
	"strings"

	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/responses"

	"github.com/runkora/kora/backend/internal/inferencegw/providers/convert"
)

func validateChat(p *openai.ChatCompletionNewParams) error {
	switch {
	case p.N.Value > 1:
		return unavailable("multiple choices")
	case p.Stop.OfString.Valid() || len(p.Stop.OfStringArray) > 0:
		return unavailable("stop")
	case !param.IsOmitted(p.Audio) || len(p.Modalities) > 0:
		return unavailable("modalities")
	case len(p.Functions) > 0 || !param.IsOmitted(p.FunctionCall):
		return unsupported("legacy functions")
	case !param.IsOmitted(p.Prediction):
		return unavailable("prediction")
	case !param.IsOmitted(p.WebSearchOptions):
		return unavailable("web search options")
	case p.ToolChoice.OfAllowedTools != nil || p.ToolChoice.OfCustomToolChoice != nil:
		return unsupported("tool choice")
	}
	return nil
}

func chatRequestForRoute(ctx context.Context, c responsesTarget, p openai.ChatCompletionNewParams) (responses.ResponseNewParams, error) {
	if err := convert.CheckSampling(ctx, c.Name(), &p); err != nil {
		return responses.ResponseNewParams{}, err
	}
	return chatRequest(p)
}

func chatRequest(p openai.ChatCompletionNewParams) (responses.ResponseNewParams, error) {
	var q responses.ResponseNewParams
	if err := validateChat(&p); err != nil {
		return q, err
	}
	q = responses.ResponseNewParams{Model: p.Model, MaxOutputTokens: p.MaxCompletionTokens, Temperature: p.Temperature, TopP: p.TopP,
		ParallelToolCalls: p.ParallelToolCalls, Store: p.Store, User: p.User, Metadata: p.Metadata, ServiceTier: responses.ResponseNewParamsServiceTier(p.ServiceTier),
		PromptCacheKey: p.PromptCacheKey, PromptCacheRetention: responses.ResponseNewParamsPromptCacheRetention(p.PromptCacheRetention), SafetyIdentifier: p.SafetyIdentifier, TopLogprobs: p.TopLogprobs}
	if p.Logprobs.Value {
		q.Include = []responses.ResponseIncludable{"message.output_text.logprobs"}
	}
	if !q.MaxOutputTokens.Valid() {
		q.MaxOutputTokens = p.MaxTokens
	}
	if !q.Store.Valid() {
		q.Store = openai.Bool(false)
	}
	q.Reasoning.Effort = p.ReasoningEffort
	q.Text.Verbosity = responses.ResponseTextConfigVerbosity(p.Verbosity)
	q.Text.Format.OfText = p.ResponseFormat.OfText
	q.Text.Format.OfJSONObject = p.ResponseFormat.OfJSONObject
	if format := p.ResponseFormat.OfJSONSchema; format != nil {
		s := format.JSONSchema
		schema, ok := s.Schema.(map[string]any)
		if !ok {
			var err error
			schema, err = transcode[object](s.Schema)
			if err != nil || schema == nil {
				return q, unsupported("JSON schema")
			}
		}
		q.Text.Format.OfJSONSchema = &responses.ResponseFormatTextJSONSchemaConfigParam{Name: s.Name, Schema: schema, Description: s.Description, Strict: s.Strict}
	}
	for _, t := range p.Tools {
		f := t.GetFunction()
		if f == nil {
			return q, unsupported("non-function tool")
		}
		q.Tools = append(q.Tools, responseTool(*f))
	}
	if p.ToolChoice.OfAuto.Valid() {
		q.ToolChoice.OfToolChoiceMode = param.NewOpt(responses.ToolChoiceOptions(p.ToolChoice.OfAuto.Value))
	}
	if f := p.ToolChoice.OfFunctionToolChoice; f != nil {
		q.ToolChoice.OfFunctionTool = &responses.ToolChoiceFunctionParam{Name: f.Function.Name}
	}
	i := responseInput{pending: convert.PendingCalls{}, items: make(responses.ResponseInputParam, 0, len(p.Messages))}
	for _, m := range p.Messages {
		if err := i.chat(m); err != nil {
			return q, err
		}
	}
	return i.finish(q)
}

func textParts(text param.Opt[string], parts []openai.ChatCompletionContentPartTextParam) string {
	if text.Valid() {
		return text.Value
	}
	var b strings.Builder
	for _, v := range parts {
		b.WriteString(v.Text)
	}
	return b.String()
}
func (i *responseInput) chat(m openai.ChatCompletionMessageParamUnion) error {
	switch {
	case m.OfDeveloper != nil:
		c := m.OfDeveloper.Content
		i.text("developer", textParts(c.OfString, c.OfArrayOfContentParts))
	case m.OfSystem != nil:
		c := m.OfSystem.Content
		i.text("system", textParts(c.OfString, c.OfArrayOfContentParts))
	case m.OfUser != nil:
		c := m.OfUser.Content
		if c.OfString.Valid() {
			i.text("user", c.OfString.Value)
		}
		for _, p := range c.OfArrayOfContentParts {
			switch {
			case p.OfText != nil:
				i.text("user", p.OfText.Text)
			case p.OfImageURL != nil:
				img := p.OfImageURL.ImageURL
				i.image(img.URL, img.Detail)
			default:
				return unsupported("user content")
			}
		}
	case m.OfAssistant != nil:
		if f := m.GetFunctionCall(); f != nil && !param.IsOmitted(*f) {
			return unsupported("legacy function_call")
		}
		return i.assistant(m.OfAssistant)
	case m.OfTool != nil:
		c := m.OfTool.Content
		return i.result(m.OfTool.ToolCallID, responses.ResponseInputItemParamOfFunctionCallOutput(textParts(c.OfString, c.OfArrayOfContentParts)))
	default:
		return unsupported("message")
	}
	return nil
}

func (i *responseInput) assistant(m *openai.ChatCompletionAssistantMessageParam) error {
	if !param.IsOmitted(m.Audio) {
		return unsupported("assistant audio")
	}
	if m.Content.OfString.Valid() && m.Content.OfString.Value != "" {
		i.text("assistant", m.Content.OfString.Value)
	}
	for _, p := range m.Content.OfArrayOfContentParts {
		switch {
		case p.OfText != nil:
			i.text("assistant", p.OfText.Text)
		case p.OfRefusal != nil:
			i.text("assistant", p.OfRefusal.Refusal)
		default:
			return unsupported("assistant content")
		}
	}
	if m.Refusal.Valid() {
		i.text("assistant", m.Refusal.Value)
	}
	for _, c := range m.ToolCalls {
		f := c.OfFunction
		if f == nil {
			return unsupported("non-function call")
		}
		if err := i.call(f.ID, f.Function.Name, f.Function.Arguments); err != nil {
			return err
		}
	}
	return nil
}
