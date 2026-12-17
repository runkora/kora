package bridge

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"

	"github.com/runkora/kora/backend/internal/inferencegw/providers/convert"
)

type object = map[string]any

// Synthetic Messages events need SDK RawJSON for both forwarding and accumulation.
func transcode[T any](src any) (T, error) {
	var dst T
	b, err := json.Marshal(src)
	if err != nil {
		return dst, fmt.Errorf("encode translation: %w", err)
	}
	if err := json.Unmarshal(b, &dst); err != nil {
		return dst, fmt.Errorf("decode translation: %w", err)
	}
	return dst, nil
}

func unsupported(field string) error {
	return &convert.TranslationError{Message: "cannot translate " + field + " to the upstream API"}
}

func unavailable(field string) error {
	return &convert.TranslationError{TargetSpecific: true, Message: "cannot translate " + field + " to the upstream API"}
}

type pendingCalls map[string]bool

func (p pendingCalls) add(id, name string) error {
	if id == "" || name == "" || p[id] {
		return unsupported("invalid or duplicate tool call")
	}
	p[id] = true
	return nil
}
func (p pendingCalls) resolve(id string) error {
	if !p[id] {
		return unsupported("unmatched tool result")
	}
	delete(p, id)
	return nil
}

func imageURL(img *anthropic.ImageBlockParam) (string, error) {
	if src := img.Source.OfURL; src != nil {
		return src.URL, nil
	}
	if src := img.Source.OfBase64; src != nil {
		return "data:" + string(src.MediaType) + ";base64," + src.Data, nil
	}
	return "", unsupported("provider file reference")
}

func function(t *anthropic.ToolParam) shared.FunctionDefinitionParam {
	schema := object{"type": "object"}
	maps.Copy(schema, t.InputSchema.ExtraFields)
	if t.InputSchema.Properties != nil {
		schema["properties"] = t.InputSchema.Properties
	}
	if t.InputSchema.Required != nil {
		schema["required"] = t.InputSchema.Required
	}
	f := shared.FunctionDefinitionParam{Name: t.Name, Parameters: schema}
	if t.Description.Valid() {
		f.Description = openai.String(t.Description.Value)
	}
	if t.Strict.Valid() {
		f.Strict = openai.Bool(t.Strict.Value)
	}
	return f
}

type messageOptions struct {
	mode, name        string
	parallel          param.Opt[bool]
	temperature, topP param.Opt[float64]
	effort            shared.ReasoningEffort
}

func options(p *anthropic.MessageNewParams) (messageOptions, error) {
	var o messageOptions
	if p.TopK.Valid() {
		return o, unavailable("top_k")
	}
	for _, t := range p.Tools {
		if t.OfTool == nil {
			return o, unavailable("hosted tool")
		}
	}
	if p.Temperature.Valid() {
		o.temperature = openai.Float(p.Temperature.Value)
	}
	if p.TopP.Valid() {
		o.topP = openai.Float(p.TopP.Value)
	}
	switch e := p.OutputConfig.Effort; e {
	case "low", "medium", "high":
		o.effort = shared.ReasoningEffort(e)
	case "max", "xhigh":
		o.effort = "xhigh"
	}
	tc := p.ToolChoice
	switch {
	case tc.OfTool != nil:
		o.name = tc.OfTool.Name
		if v := tc.OfTool.DisableParallelToolUse; v.Valid() {
			o.parallel = openai.Bool(!v.Value)
		}
	case tc.OfAuto != nil:
		o.mode = "auto"
		if v := tc.OfAuto.DisableParallelToolUse; v.Valid() {
			o.parallel = openai.Bool(!v.Value)
		}
	case tc.OfAny != nil:
		o.mode = "required"
		if v := tc.OfAny.DisableParallelToolUse; v.Valid() {
			o.parallel = openai.Bool(!v.Value)
		}
	case tc.OfNone != nil:
		o.mode = "none"
	}
	return o, nil
}

func toolArgs(t *anthropic.ToolUseBlockParam) (string, error) {
	b, err := json.Marshal(t.Input)
	if err != nil || len(b) == 0 || b[0] != '{' {
		return "", unsupported("non-object tool arguments")
	}
	return string(b), nil
}

func messagesRequest(p anthropic.MessageNewParams) (openai.ChatCompletionNewParams, error) {
	o, err := options(&p)
	if err != nil {
		return openai.ChatCompletionNewParams{}, err
	}
	q := openai.ChatCompletionNewParams{Model: p.Model, MaxTokens: openai.Int(p.MaxTokens), Temperature: o.temperature, TopP: o.topP, ReasoningEffort: o.effort, ParallelToolCalls: o.parallel}
	q.Stop.OfStringArray = p.StopSequences
	if schema := p.OutputConfig.Format.Schema; schema != nil {
		q.ResponseFormat.OfJSONSchema = &shared.ResponseFormatJSONSchemaParam{JSONSchema: shared.ResponseFormatJSONSchemaJSONSchemaParam{Name: "output", Schema: schema, Strict: openai.Bool(true)}}
	}
	for _, t := range p.Tools {
		q.Tools = append(q.Tools, openai.ChatCompletionFunctionTool(function(t.OfTool)))
	}
	if o.mode != "" {
		q.ToolChoice.OfAuto = openai.String(o.mode)
	}
	if o.name != "" {
		q.ToolChoice.OfFunctionToolChoice = &openai.ChatCompletionNamedToolChoiceParam{Function: openai.ChatCompletionNamedToolChoiceFunctionParam{Name: o.name}}
	}
	q.Messages = make([]openai.ChatCompletionMessageParamUnion, 0, len(p.System)+len(p.Messages))
	for _, s := range p.System {
		q.Messages = append(q.Messages, openai.SystemMessage(s.Text))
	}
	pending := pendingCalls{}
	for _, m := range p.Messages {
		if err := appendChatMessage(&q, m, pending); err != nil {
			return q, err
		}
	}
	if len(pending) != 0 {
		return q, unsupported("tool call without a result")
	}
	return q, nil
}

func appendChatMessage(q *openai.ChatCompletionNewParams, m anthropic.MessageParam, pending pendingCalls) error {
	switch m.Role {
	case "system":
		for _, b := range m.Content {
			if b.OfText == nil {
				return unsupported("system content")
			}
			q.Messages = append(q.Messages, openai.SystemMessage(b.OfText.Text))
		}
	case "assistant":
		return appendChatAssistant(q, m, pending)
	case "user":
		return appendChatUser(q, m, pending)
	default:
		return unsupported("message role")
	}
	return nil
}

func appendChatUser(q *openai.ChatCompletionNewParams, m anthropic.MessageParam, pending pendingCalls) error {
	var parts []openai.ChatCompletionContentPartUnionParam
	flush := func() {
		if len(parts) == 1 && parts[0].OfText != nil {
			q.Messages = append(q.Messages, openai.UserMessage(parts[0].OfText.Text))
		} else if len(parts) > 0 {
			q.Messages = append(q.Messages, openai.UserMessage(parts))
		}
		parts = nil
	}
	for _, b := range m.Content {
		switch {
		case b.OfText != nil:
			parts = append(parts, openai.TextContentPart(b.OfText.Text))
		case b.OfImage != nil:
			url, err := imageURL(b.OfImage)
			if err != nil {
				return err
			}
			parts = append(parts, openai.ImageContentPart(openai.ChatCompletionContentPartImageImageURLParam{URL: url}))
		case b.OfToolResult != nil:
			flush()
			t := b.OfToolResult
			if err := pending.resolve(t.ToolUseID); err != nil {
				return err
			}
			var result strings.Builder
			if t.IsError.Value {
				result.WriteString("Tool error: ")
			}
			for _, part := range t.Content {
				if part.OfText == nil {
					return unavailable("non-text Chat tool result")
				}
				result.WriteString(part.OfText.Text)
			}
			q.Messages = append(q.Messages, openai.ToolMessage(result.String(), t.ToolUseID))
		default:
			return unsupported("user content")
		}
	}
	flush()
	return nil
}

type responseInput struct {
	items   responses.ResponseInputParam
	pending pendingCalls
}

func (i *responseInput) text(role, text string) {
	i.items = append(i.items, responses.ResponseInputItemParamOfMessage(text, responses.EasyInputMessageRole(role)))
}
func (i *responseInput) call(id, name, args string) error {
	if err := i.pending.add(id, name); err != nil {
		return err
	}
	i.items = append(i.items, responses.ResponseInputItemParamOfFunctionCall(args, id, name))
	return nil
}
func (i *responseInput) result(id string, item responses.ResponseInputItemUnionParam) error {
	if err := i.pending.resolve(id); err != nil {
		return err
	}
	item.OfFunctionCallOutput.CallID = openai.String(id)
	i.items = append(i.items, item)
	return nil
}
func (i *responseInput) finish(q responses.ResponseNewParams) (responses.ResponseNewParams, error) {
	if len(i.pending) > 0 {
		return q, unsupported("tool call without a result")
	}
	if len(i.items) == 0 {
		return q, unsupported("empty input")
	}
	q.Input.OfInputItemList = i.items
	return q, nil
}

func responseTool(f shared.FunctionDefinitionParam) responses.ToolUnionParam {
	// Responses defaults to strict, while Chat and Messages default to permissive.
	t := responses.ToolParamOfFunction(f.Name, f.Parameters, f.Strict.Value)
	t.OfFunction.Description = f.Description
	return t
}

func messagesResponsesRequest(p anthropic.MessageNewParams) (responses.ResponseNewParams, error) {
	var q responses.ResponseNewParams
	if len(p.StopSequences) > 0 {
		return q, unavailable("stop sequences")
	}
	o, err := options(&p)
	if err != nil {
		return q, err
	}
	q.Model = p.Model
	q.Store = openai.Bool(false)
	q.MaxOutputTokens = openai.Int(p.MaxTokens)
	q.Temperature, q.TopP, q.ParallelToolCalls = o.temperature, o.topP, o.parallel
	q.Reasoning.Effort = o.effort
	if schema := p.OutputConfig.Format.Schema; schema != nil {
		q.Text.Format.OfJSONSchema = &responses.ResponseFormatTextJSONSchemaConfigParam{Name: "output", Schema: schema, Strict: openai.Bool(true)}
	}
	for _, t := range p.Tools {
		q.Tools = append(q.Tools, responseTool(function(t.OfTool)))
	}
	if o.mode != "" {
		q.ToolChoice.OfToolChoiceMode = param.NewOpt(responses.ToolChoiceOptions(o.mode))
	}
	if o.name != "" {
		q.ToolChoice.OfFunctionTool = &responses.ToolChoiceFunctionParam{Name: o.name}
	}
	size := len(p.System)
	for idx := range p.Messages {
		size += len(p.Messages[idx].Content)
	}
	i := responseInput{pending: pendingCalls{}, items: make(responses.ResponseInputParam, 0, size)}
	for _, s := range p.System {
		i.text("system", s.Text)
	}
	for _, m := range p.Messages {
		for _, b := range m.Content {
			if err := i.block(string(m.Role), b); err != nil {
				return q, err
			}
		}
	}
	return i.finish(q)
}

func (i *responseInput) block(role string, b anthropic.ContentBlockParamUnion) error {
	switch {
	case b.OfText != nil:
		i.text(role, b.OfText.Text)
	case b.OfImage != nil && role == "user":
		url, err := imageURL(b.OfImage)
		if err != nil {
			return err
		}
		i.image(url, "auto")
	case b.OfToolUse != nil && role == "assistant":
		t := b.OfToolUse
		args, err := toolArgs(t)
		if err != nil {
			return err
		}
		return i.call(t.ID, t.Name, args)
	case b.OfToolResult != nil && role == "user":
		return i.toolResult(b.OfToolResult)
	case b.OfThinking != nil || b.OfRedactedThinking != nil:
		return nil
	default:
		return unsupported("message content")
	}
	return nil
}

func (i *responseInput) image(url, detail string) {
	if detail == "" {
		detail = "auto"
	}
	part := responses.ResponseInputContentParamOfInputImage(responses.ResponseInputImageDetail(detail))
	part.OfInputImage.ImageURL = openai.String(url)
	i.items = append(i.items, responses.ResponseInputItemParamOfMessage(responses.ResponseInputMessageContentListParam{part}, "user"))
}

func (i *responseInput) toolResult(t *anthropic.ToolResultBlockParam) error {
	var parts responses.ResponseFunctionCallOutputItemListParam
	if t.IsError.Value {
		parts = append(parts, responses.ResponseFunctionCallOutputItemParamOfInputText("Tool error: "))
	}
	for _, p := range t.Content {
		switch {
		case p.OfText != nil:
			parts = append(parts, responses.ResponseFunctionCallOutputItemParamOfInputText(p.OfText.Text))
		case p.OfImage != nil:
			url, err := imageURL(p.OfImage)
			if err != nil {
				return err
			}
			parts = append(parts, responses.ResponseFunctionCallOutputItemUnionParam{OfInputImage: &responses.ResponseInputImageContentParam{ImageURL: openai.String(url), Detail: "auto"}})
		default:
			return unsupported("tool result content")
		}
	}
	if len(parts) == 0 {
		return i.result(t.ToolUseID, responses.ResponseInputItemParamOfFunctionCallOutput(""))
	}
	if len(parts) == 1 && parts[0].OfInputText != nil {
		return i.result(t.ToolUseID, responses.ResponseInputItemParamOfFunctionCallOutput(parts[0].OfInputText.Text))
	}
	return i.result(t.ToolUseID, responses.ResponseInputItemParamOfFunctionCallOutput(parts))
}

func appendChatAssistant(q *openai.ChatCompletionNewParams, m anthropic.MessageParam, pending pendingCalls) error {
	var a openai.ChatCompletionAssistantMessageParam
	var text strings.Builder
	for _, b := range m.Content {
		switch {
		case b.OfText != nil:
			text.WriteString(b.OfText.Text)
		case b.OfToolUse != nil:
			t := b.OfToolUse
			if err := pending.add(t.ID, t.Name); err != nil {
				return err
			}
			args, err := toolArgs(t)
			if err != nil {
				return err
			}
			a.ToolCalls = append(a.ToolCalls, openai.ChatCompletionMessageToolCallUnionParam{OfFunction: &openai.ChatCompletionMessageFunctionToolCallParam{ID: t.ID, Function: openai.ChatCompletionMessageFunctionToolCallFunctionParam{Name: t.Name, Arguments: args}}})
		case b.OfThinking != nil || b.OfRedactedThinking != nil:
			continue
		default:
			return unsupported("assistant content")
		}
	}
	if text.Len() > 0 {
		a.Content.OfString = openai.String(text.String())
	}
	if text.Len() > 0 || len(a.ToolCalls) > 0 {
		q.Messages = append(q.Messages, openai.ChatCompletionMessageParamUnion{OfAssistant: &a})
	}
	return nil
}
