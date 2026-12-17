package convert

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	openai "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/packages/respjson"
	"github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"
	"github.com/openai/openai-go/v3/shared/constant"
)

// ResponsesParamsToChatCompletionParams translates a Responses API request to an
// OpenAI ChatCompletionNewParams. Used by the ResponsesViaChat bridge to
// route models through Chat Completions when the client is using the Responses
// API wire format.
//
// Translation contract (see docs/adr/2026-05-03-embeddings-and-responses-api-endpoints.md "Bridge Limitations"):
//   - PreviousResponseID is rejected as INVALID_REQUEST.
//   - system / developer role messages are emitted as system Chat Completions
//     messages.
//   - function-call and function-call-output input items are translated to
//     assistant tool-call messages and tool-role messages so multi-turn agentic
//     flows work end-to-end.
//   - Custom function tools (params.Tools.OfFunction) are translated; built-in
//     Responses tools (file_search, web_search, code_interpreter, mcp, …) are
//     dropped — Chat Completions does not host them in the same shape.
//   - Input items of types other than easy_input_message / message /
//     function_call / function_call_output are skipped.
func ResponsesParamsToChatCompletionParams(params responses.ResponseNewParams) (openai.ChatCompletionNewParams, error) {
	if params.PreviousResponseID.Valid() {
		return openai.ChatCompletionNewParams{}, &TranslationError{
			Message: "previous_response_id is not supported via the Chat Completions bridge; " +
				"inline conversation history in the Input field instead",
		}
	}

	if err := validateResponses(&params); err != nil {
		return openai.ChatCompletionNewParams{}, err
	}
	for _, item := range params.Input.OfInputItemList {
		if out := item.OfFunctionCallOutput; out != nil {
			for _, part := range out.Output.OfResponseFunctionCallOutputItemArray {
				if part.OfInputText == nil {
					return openai.ChatCompletionNewParams{}, &TranslationError{Message: "Chat requires text tool results"}
				}
			}
		}
	}
	var msgs []openai.ChatCompletionMessageParamUnion
	if params.Instructions.Valid() {
		msgs = append(msgs, openai.SystemMessage(params.Instructions.Value))
	}
	msgs = append(msgs, responsesInputToChatMessages(params.Input)...)

	// MaxOutputTokens, Temperature, TopP, and ParallelToolCalls are all
	// param.Opt[T] from the same openai-go/packages/param package, so they
	// assign directly — no value extraction needed.
	return openai.ChatCompletionNewParams{
		Model:             params.Model,
		Messages:          msgs,
		MaxTokens:         params.MaxOutputTokens,
		Temperature:       params.Temperature,
		TopP:              params.TopP,
		Tools:             convertResponsesToolsToChatCompletion(params.Tools),
		ToolChoice:        chatCompletionToolChoice(params.ToolChoice),
		ParallelToolCalls: params.ParallelToolCalls,
		ResponseFormat:    chatCompletionResponseFormat(params.Text.Format),
		ReasoningEffort:   params.Reasoning.Effort, Verbosity: openai.ChatCompletionNewParamsVerbosity(params.Text.Verbosity),
		Store: params.Store, Metadata: params.Metadata, SafetyIdentifier: params.SafetyIdentifier, PromptCacheKey: params.PromptCacheKey, User: params.User,
		ServiceTier: openai.ChatCompletionNewParamsServiceTier(params.ServiceTier), PromptCacheRetention: openai.ChatCompletionNewParamsPromptCacheRetention(params.PromptCacheRetention),
	}, nil
}

// chatCompletionToolChoice translates a Responses API tool_choice to the Chat
// Completions union. Hosted and MCP tool choices are not representable in Chat
// Completions and are ignored (they have no function equivalent).
func chatCompletionToolChoice(tc responses.ResponseNewParamsToolChoiceUnion) openai.ChatCompletionToolChoiceOptionUnionParam {
	if tc.OfToolChoiceMode.Valid() {
		return openai.ChatCompletionToolChoiceOptionUnionParam{
			OfAuto: openai.String(string(tc.OfToolChoiceMode.Value)),
		}
	}
	if fn := tc.OfFunctionTool; fn != nil {
		return openai.ChatCompletionToolChoiceOptionUnionParam{
			OfFunctionToolChoice: &openai.ChatCompletionNamedToolChoiceParam{
				Function: openai.ChatCompletionNamedToolChoiceFunctionParam{Name: fn.Name},
			},
		}
	}
	return openai.ChatCompletionToolChoiceOptionUnionParam{}
}

// chatCompletionResponseFormat translates a Responses API text.format to the
// Chat Completions response_format union. The Strict and Description fields on
// both JSON schema types are param.Opt[T] from the same package and assign directly.
func chatCompletionResponseFormat(f responses.ResponseFormatTextConfigUnionParam) openai.ChatCompletionNewParamsResponseFormatUnion {
	if js := f.OfJSONSchema; js != nil {
		return openai.ChatCompletionNewParamsResponseFormatUnion{
			OfJSONSchema: &shared.ResponseFormatJSONSchemaParam{
				JSONSchema: shared.ResponseFormatJSONSchemaJSONSchemaParam{
					Name:        js.Name,
					Schema:      js.Schema,
					Strict:      js.Strict,
					Description: js.Description,
				},
			},
		}
	}
	if f.OfJSONObject != nil {
		return openai.ChatCompletionNewParamsResponseFormatUnion{OfJSONObject: &shared.ResponseFormatJSONObjectParam{}}
	}
	if f.OfText != nil {
		return openai.ChatCompletionNewParamsResponseFormatUnion{OfText: &shared.ResponseFormatTextParam{}}
	}
	return openai.ChatCompletionNewParamsResponseFormatUnion{}
}

func responsesInputToChatMessages(input responses.ResponseNewParamsInputUnion) []openai.ChatCompletionMessageParamUnion {
	if input.OfString.Valid() {
		return []openai.ChatCompletionMessageParamUnion{
			openai.UserMessage(input.OfString.Value),
		}
	}
	if len(input.OfInputItemList) > 0 {
		return convertResponsesItemsToChatMessages(input.OfInputItemList)
	}
	return nil
}

// convertResponsesItemsToChatMessages walks the Responses input item list and
// produces a Chat Completions message sequence. Adjacent function_call items
// are coalesced into a single assistant message carrying multiple tool_calls,
// matching the canonical Chat Completions tool-use shape.
func convertResponsesItemsToChatMessages(items []responses.ResponseInputItemUnionParam) []openai.ChatCompletionMessageParamUnion {
	var (
		msgs        []openai.ChatCompletionMessageParamUnion
		pendingTool []openai.ChatCompletionMessageToolCallUnionParam
	)
	flushPendingTool := func() {
		if len(pendingTool) == 0 {
			return
		}
		assistant := openai.ChatCompletionAssistantMessageParam{ToolCalls: pendingTool}
		msgs = append(msgs, openai.ChatCompletionMessageParamUnion{OfAssistant: &assistant})
		pendingTool = nil
	}

	for _, item := range items {
		switch {
		case item.OfMessage != nil:
			flushPendingTool()
			if msg := convertEasyMessageToChat(item.OfMessage); msg != nil {
				msgs = append(msgs, *msg)
			}

		case item.OfInputMessage != nil:
			flushPendingTool()
			if msg := convertInputMessageParamToChat(item.OfInputMessage); msg != nil {
				msgs = append(msgs, *msg)
			}

		case item.OfOutputMessage != nil:
			flushPendingTool()
			if text := outputHistory(item.OfOutputMessage); text != "" {
				a := openai.ChatCompletionAssistantMessageParam{}
				a.Content.OfString = openai.String(text)
				msgs = append(msgs, openai.ChatCompletionMessageParamUnion{OfAssistant: &a})
			}
		case item.OfFunctionCall != nil:
			fc := item.OfFunctionCall
			pendingTool = append(pendingTool, openai.ChatCompletionMessageToolCallUnionParam{
				OfFunction: &openai.ChatCompletionMessageFunctionToolCallParam{
					ID: fc.CallID,
					Function: openai.ChatCompletionMessageFunctionToolCallFunctionParam{
						Name:      joinToolName(fc.Namespace.Value, fc.Name),
						Arguments: fc.Arguments,
					},
				},
			})

		case item.OfFunctionCallOutput != nil:
			flushPendingTool()
			fco := item.OfFunctionCallOutput
			// A list with no text part is skipped rather than sent as an empty result.
			text, ok := functionCallOutputText(fco.Output)
			if !ok {
				continue
			}
			msgs = append(msgs, openai.ToolMessage(text, fco.CallID.Value))
		}
	}
	flushPendingTool()
	return msgs
}

func convertEasyMessageToChat(m *responses.EasyInputMessageParam) *openai.ChatCompletionMessageParamUnion {
	text := extractEasyMessageText(m)
	switch m.Role {
	case responses.EasyInputMessageRoleUser:
		msg := responsesUserMessage(text, m.Content.OfInputItemContentList)
		return &msg
	case responses.EasyInputMessageRoleSystem, responses.EasyInputMessageRoleDeveloper:
		msg := openai.SystemMessage(text)
		return &msg
	case responses.EasyInputMessageRoleAssistant:
		msg := openai.AssistantMessage(text)
		return &msg
	}
	return nil
}

func convertInputMessageParamToChat(m *responses.ResponseInputItemMessageParam) *openai.ChatCompletionMessageParamUnion {
	text := extractContentListText(m.Content)
	switch m.Role {
	case "user":
		msg := responsesUserMessage(text, m.Content)
		return &msg
	case "system", "developer":
		msg := openai.SystemMessage(text)
		return &msg
	case "assistant":
		msg := openai.AssistantMessage(text)
		return &msg
	}
	return nil
}

// convertResponsesToolsToChatCompletion translates Responses API function tools
// to ChatCompletion tool params. A namespace tool's functions become tools
// named joinToolName(namespace, name): Chat Completions has no namespaces, and
// Codex puts MCP tools in one. Built-in tools (file_search, web_search, etc.)
// are silently dropped — they are not supported via Chat Completions.
func convertResponsesToolsToChatCompletion(tools []responses.ToolUnionParam) []openai.ChatCompletionToolUnionParam {
	out := make([]openai.ChatCompletionToolUnionParam, 0, len(tools))
	for _, t := range tools {
		switch {
		case t.OfFunction != nil:
			out = append(out, chatCompletionTool(t.OfFunction.Name, t.OfFunction.Description, t.OfFunction.Parameters, t.OfFunction.Strict))
		case t.OfNamespace != nil:
			for _, inner := range t.OfNamespace.Tools {
				if fn := inner.OfFunction; fn != nil {
					out = append(out, chatCompletionTool(joinToolName(t.OfNamespace.Name, fn.Name), fn.Description, namespaceParams(fn.Parameters), fn.Strict))
				}
			}
		}
	}
	return out
}

func chatCompletionTool(name string, description param.Opt[string], parameters map[string]any, strict param.Opt[bool]) openai.ChatCompletionToolUnionParam {
	def := openai.FunctionDefinitionParam{
		Name:       name,
		Parameters: parameters, Strict: strict,
	}
	if description.Valid() {
		def.Description = openai.String(description.Value)
	}
	return openai.ChatCompletionFunctionTool(def)
}

// ChatCompletionToResponsesResponse converts an openai.ChatCompletion to a
// responses.Response. Used by the ResponsesViaChat bridge to return
// Chat Completions model responses in the Responses API wire format.
func ChatCompletionToResponsesResponse(completion *openai.ChatCompletion, names ToolNames) *responses.Response {
	var outputItems []responses.ResponseOutputItemUnion
	var finish string
	if len(completion.Choices) > 0 {
		finish = completion.Choices[0].FinishReason
	}
	status, details := responseFinish(finish)

	if len(completion.Choices) > 0 {
		choice := completion.Choices[0]
		msg := choice.Message

		if text := ChatReasoning(msg.JSON.ExtraFields); text != "" {
			outputItems = append(outputItems, reasoningItem(reasoningID(completion.ID, 0), text))
		}
		var content []responses.ResponseOutputMessageContentUnion
		if msg.Content != "" {
			content = []responses.ResponseOutputMessageContentUnion{newOutputTextContent(msg.Content)}
		}
		if msg.Refusal != "" {
			content = append(content, responses.ResponseOutputMessageContentUnion{Type: "refusal", Refusal: msg.Refusal})
		}
		outputItems = append(outputItems, newMessageItem(completion.ID, string(status), content))

		for _, tc := range msg.ToolCalls {
			if status == responses.ResponseStatusIncomplete {
				break
			}
			namespace, name := names.split(tc.Function.Name)
			outputItems = append(outputItems, newFunctionCallItem(
				tc.ID, tc.ID, namespace, name, tc.Function.Arguments,
			))
		}
	}

	return &responses.Response{
		ID:                completion.ID,
		Object:            constant.Response("response"),
		Model:             completion.Model,
		Status:            status,
		IncompleteDetails: details,
		Output:            outputItems,
		Usage:             chatResponseUsage(completion.Usage),
	}
}

// ChatReasoning reads reasoning_content. Kimi and other reasoning models add it
// to Chat messages and deltas outside the OpenAI schema.
func ChatReasoning(extra map[string]respjson.Field) string {
	var text string
	if f, ok := extra["reasoning_content"]; ok {
		_ = json.Unmarshal([]byte(f.Raw()), &text)
	}
	return text
}

// synthesisedPrefix marks the reasoning items a Chat bridge emits. They carry
// no encrypted content and no upstream knows their ids.
const synthesisedPrefix = "rs_chat_"

func reasoningID(completionID string, index int) string {
	return synthesisedPrefix + completionID + "_" + strconv.Itoa(index)
}

// SynthesisedReasoning reports whether a history item is a reasoning item a
// Chat bridge emitted. It is the gateway's own output. Dropping it loses nothing.
func SynthesisedReasoning(r *responses.ResponseReasoningItemParam) bool {
	return strings.HasPrefix(r.ID, synthesisedPrefix) && !r.EncryptedContent.Valid()
}

// A Chat target returns raw reasoning text, which Responses carries as
// reasoning_text content. It has no summary or encrypted content.
func reasoningItem(id, text string) responses.ResponseOutputItemUnion {
	content := []any{}
	if text != "" {
		content = append(content, map[string]any{"type": "reasoning_text", "text": text})
	}
	return outputItem(map[string]any{"type": "reasoning", "id": id, "summary": []any{}, "content": content})
}

// rawEvent keeps the wire JSON. The handler writes it verbatim, including a
// zero output_index.
func rawEvent(fields map[string]any) responses.ResponseStreamEventUnion {
	b, err := json.Marshal(fields)
	if err != nil {
		panic(fmt.Sprintf("encode stream event: %v", err))
	}
	var ev responses.ResponseStreamEventUnion
	if err := json.Unmarshal(b, &ev); err != nil {
		panic(fmt.Sprintf("decode stream event: %v", err))
	}
	return ev
}

// pendingChatToolCall accumulates a streaming tool_call across deltas.
type pendingChatToolCall struct {
	id      string
	name    string
	argsBuf strings.Builder
}

// ChatCompletionsStreamState holds inter-event state for translating a
// sequence of OpenAI ChatCompletionChunk events into Responses API stream events.
// Create one per stream with NewChatCompletionsStreamState.
type ChatCompletionsStreamState struct {
	CompletionID string
	Model        string
	textBuf      strings.Builder
	refusalBuf   strings.Builder
	reasoningBuf strings.Builder
	// output holds the reasoning and message items in the order they opened.
	output               []responses.ResponseOutputItemUnion
	messageIndex         int
	messageOpen          bool
	reasoningIndex       int
	reasoningOpen        bool
	toolCalls            map[int64]*pendingChatToolCall
	toolOrder            []int64
	seqNum               int64
	started              bool
	pendingCompletedResp *responses.Response // deferred until the usage chunk arrives
	names                ToolNames
}

// NewChatCompletionsStreamState initializes state for a new stream.
func NewChatCompletionsStreamState(names ToolNames) *ChatCompletionsStreamState {
	return &ChatCompletionsStreamState{toolCalls: map[int64]*pendingChatToolCall{}, names: names}
}

func (s *ChatCompletionsStreamState) nextSeq() int64 {
	s.seqNum++
	return s.seqNum
}

func (s *ChatCompletionsStreamState) partialResponse() responses.Response {
	return responses.Response{
		ID:     s.CompletionID,
		Object: constant.Response("response"),
		Model:  s.Model,
		Status: "in_progress",
	}
}

func (s *ChatCompletionsStreamState) completedToolItems() []responses.ResponseOutputItemUnion {
	out := make([]responses.ResponseOutputItemUnion, 0, len(s.toolOrder))
	for _, idx := range s.toolOrder {
		t := s.toolCalls[idx]
		args := t.argsBuf.String()
		if args == "" {
			args = "{}"
		}
		namespace, name := s.names.split(t.name)
		out = append(out, newFunctionCallItem(t.id, t.id, namespace, name, args))
	}
	return out
}

// FlushPendingCompletion emits the deferred response.completed event, populating
// usage from the provided token counts. Must be called after the upstream stream
// ends to guarantee the terminal event is always sent even when the provider
// does not return a usage chunk (e.g. stream_options not supported).
func (s *ChatCompletionsStreamState) FlushPendingCompletion(inputTokens, outputTokens, totalTokens int64) *responses.ResponseStreamEventUnion {
	if s.pendingCompletedResp == nil {
		return nil
	}
	s.pendingCompletedResp.Usage = responses.ResponseUsage{
		InputTokens:  inputTokens,
		OutputTokens: outputTokens,
		TotalTokens:  totalTokens,
	}
	ev := responses.ResponseStreamEventUnion{
		Type:           "response." + string(s.pendingCompletedResp.Status),
		SequenceNumber: s.nextSeq(),
		Response:       *s.pendingCompletedResp,
	}
	s.pendingCompletedResp = nil
	return &ev
}

// finishEvents builds the terminal pre-completion events on FinishReason and
// stores the pending completed response for deferred emission by FlushPendingCompletion.
// response.completed itself is NOT included — it is deferred until usage is available.
func (s *ChatCompletionsStreamState) finishEvents(finishReason string) []responses.ResponseStreamEventUnion {
	events := s.openMessage(nil)
	fullText := s.textBuf.String()
	status, details := responseFinish(finishReason)
	var toolItems []responses.ResponseOutputItemUnion
	if status == responses.ResponseStatusCompleted {
		toolItems = s.completedToolItems()
	}
	var content []responses.ResponseOutputMessageContentUnion
	if fullText != "" {
		content = []responses.ResponseOutputMessageContentUnion{newOutputTextContent(fullText)}
	}
	refusal := s.refusalBuf.String()
	if refusal != "" {
		content = append(content, responses.ResponseOutputMessageContentUnion{Type: "refusal", Refusal: refusal})
	}
	completedMsg := newMessageItem(s.CompletionID, string(status), content)
	msgIndex := int64(s.messageIndex)
	for i, part := range content {
		ev := responses.ResponseStreamEventUnion{Type: "response.output_text.done", ItemID: s.CompletionID, OutputIndex: msgIndex, ContentIndex: int64(i), SequenceNumber: s.nextSeq(), Text: part.Text}
		if part.Type == "refusal" {
			ev.Type = "response.refusal.done"
			ev.Refusal = refusal
			ev.Part = responses.ResponseStreamEventUnionPart{Type: "refusal", Refusal: refusal}
		}
		events = append(events, ev)
		ev.SequenceNumber = s.nextSeq()
		ev.Type = "response.content_part.done"
		events = append(events, ev)
	}
	events = append(events, responses.ResponseStreamEventUnion{Type: "response.output_item.done", SequenceNumber: s.nextSeq(), OutputIndex: msgIndex, Item: completedMsg})
	s.output[s.messageIndex] = completedMsg
	events = s.closeReasoning(events)
	first := len(s.output)
	s.pendingCompletedResp = &responses.Response{
		ID:                s.CompletionID,
		Object:            constant.Response("response"),
		Model:             s.Model,
		Status:            status,
		IncompleteDetails: details,
		Output:            append(s.output, toolItems...),
	}
	// Each tool call is announced as its own output item. Clients such as Codex
	// collect calls from output_item.done and ignore the output of response.completed.
	for i, item := range toolItems {
		idx := int64(first + i)
		call := item.AsFunctionCall()
		events = append(events,
			responses.ResponseStreamEventUnion{Type: "response.output_item.added", SequenceNumber: s.nextSeq(), OutputIndex: idx, Item: item},
			responses.ResponseStreamEventUnion{Type: "response.function_call_arguments.done", SequenceNumber: s.nextSeq(), ItemID: call.ID, OutputIndex: idx, Arguments: call.Arguments},
			responses.ResponseStreamEventUnion{Type: "response.output_item.done", SequenceNumber: s.nextSeq(), OutputIndex: idx, Item: item},
		)
	}
	return events
}

// ChatCompletionChunkToResponsesEvents translates one OpenAI ChatCompletionChunk
// into zero or more Responses API stream events. The caller must process chunks
// in order; state carries context across chunks within the same stream.
//
// Tool-call deltas are accumulated. At the finish each call is emitted as its own
// output item, and again in the terminal response.completed event, matching the
// non-streaming bridge's output shape.
func ChatCompletionChunkToResponsesEvents(chunk openai.ChatCompletionChunk, s *ChatCompletionsStreamState) []responses.ResponseStreamEventUnion {
	var events []responses.ResponseStreamEventUnion

	if !s.started && chunk.ID != "" {
		s.CompletionID = chunk.ID
		s.Model = chunk.Model
		s.started = true
		r := s.partialResponse()
		events = append(events,
			responses.ResponseStreamEventUnion{Type: "response.created", SequenceNumber: s.nextSeq(), Response: r},
			responses.ResponseStreamEventUnion{Type: "response.in_progress", SequenceNumber: s.nextSeq(), Response: r},
		)
	}

	for _, choice := range chunk.Choices {
		events = s.appendContent(events, choice.Delta)
		// Accumulate tool-call deltas. They are emitted in the final
		// response.completed event so the streaming and non-streaming bridge
		// outputs agree on shape for tool calls.
		for _, tc := range choice.Delta.ToolCalls {
			pc, ok := s.toolCalls[tc.Index]
			if !ok {
				pc = &pendingChatToolCall{}
				s.toolCalls[tc.Index] = pc
				s.toolOrder = append(s.toolOrder, tc.Index)
			}
			if tc.ID != "" {
				pc.id = tc.ID
			}
			if tc.Function.Name != "" {
				pc.name = tc.Function.Name
			}
			if tc.Function.Arguments != "" {
				pc.argsBuf.WriteString(tc.Function.Arguments)
			}
		}

		if choice.FinishReason != "" {
			events = append(events, s.finishEvents(choice.FinishReason)...)
		}
	}

	// Handle the trailing usage chunk sent by providers that support
	// stream_options.include_usage. This chunk has empty Choices and
	// non-zero Usage; flush the deferred response.completed with real token counts.
	if hasChatUsage(chunk.Usage) {
		if ev := s.FlushPendingCompletion(0, 0, 0); ev != nil {
			ev.Response.Usage = chatResponseUsage(chunk.Usage)
			events = append(events, *ev)
		}
	}

	return events
}

// namespaceParams returns a namespaced function's JSON schema, or nil when it
// is not an object.
func namespaceParams(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func chatResponseUsage(u openai.CompletionUsage) responses.ResponseUsage {
	total := u.TotalTokens
	if total == 0 {
		total = u.PromptTokens + u.CompletionTokens
	}
	return responses.ResponseUsage{
		InputTokens: u.PromptTokens, OutputTokens: u.CompletionTokens, TotalTokens: total,
		InputTokensDetails:  responses.ResponseUsageInputTokensDetails{CachedTokens: u.PromptTokensDetails.CachedTokens},
		OutputTokensDetails: responses.ResponseUsageOutputTokensDetails{ReasoningTokens: u.CompletionTokensDetails.ReasoningTokens},
	}
}

func hasChatUsage(u openai.CompletionUsage) bool {
	return u.TotalTokens > 0 || u.PromptTokens > 0 || u.CompletionTokens > 0
}

// Keep the original text-only wire shape for providers that expect a string.
func responsesUserMessage(text string, parts responses.ResponseInputMessageContentListParam) openai.ChatCompletionMessageParamUnion {
	var out []openai.ChatCompletionContentPartUnionParam
	hasImage := false
	for _, part := range parts {
		switch {
		case part.OfInputText != nil:
			out = append(out, openai.TextContentPart(part.OfInputText.Text))
		case part.OfInputImage != nil && part.OfInputImage.ImageURL.Valid():
			hasImage = true
			img := part.OfInputImage
			out = append(out, openai.ImageContentPart(openai.ChatCompletionContentPartImageImageURLParam{URL: img.ImageURL.Value, Detail: string(img.Detail)}))
		}
	}
	if !hasImage {
		return openai.UserMessage(text)
	}
	return openai.UserMessage(out)
}

func (s *ChatCompletionsStreamState) appendContent(events []responses.ResponseStreamEventUnion, d openai.ChatCompletionChunkChoiceDelta) []responses.ResponseStreamEventUnion {
	events = s.appendReasoning(events, ChatReasoning(d.JSON.ExtraFields))
	if d.Content != "" || d.Refusal != "" {
		events = s.openMessage(events)
	}
	msgIndex := int64(s.messageIndex)
	// Accumulate text deltas and stream them through.
	if text := d.Content; text != "" {
		if s.textBuf.Len() == 0 {
			events = append(events, responses.ResponseStreamEventUnion{Type: "response.content_part.added", SequenceNumber: s.nextSeq(), ItemID: s.CompletionID, OutputIndex: msgIndex})
		}
		s.textBuf.WriteString(text)
		events = append(events, responses.ResponseStreamEventUnion{
			Type:           "response.output_text.delta",
			SequenceNumber: s.nextSeq(),
			ItemID:         s.CompletionID,
			OutputIndex:    msgIndex,
			ContentIndex:   0,
			Text:           text,
		})
	}

	if refusal := d.Refusal; refusal != "" {
		var idx int64
		if s.textBuf.Len() > 0 {
			idx = 1
		}
		if s.refusalBuf.Len() == 0 {
			events = append(events, responses.ResponseStreamEventUnion{Type: "response.content_part.added", SequenceNumber: s.nextSeq(), ItemID: s.CompletionID, OutputIndex: msgIndex, ContentIndex: idx, Part: responses.ResponseStreamEventUnionPart{Type: "refusal"}})
		}
		s.refusalBuf.WriteString(refusal)
		events = append(events, responses.ResponseStreamEventUnion{Type: "response.refusal.delta", SequenceNumber: s.nextSeq(), ItemID: s.CompletionID, OutputIndex: msgIndex, ContentIndex: idx, Delta: refusal})
	}
	return events
}

// openMessage announces the message item on its first content. Open reasoning
// closes first and keeps the earlier output index.
func (s *ChatCompletionsStreamState) openMessage(events []responses.ResponseStreamEventUnion) []responses.ResponseStreamEventUnion {
	if s.messageOpen {
		return events
	}
	events = s.closeReasoning(events)
	s.messageOpen = true
	s.messageIndex = len(s.output)
	item := newMessageItem(s.CompletionID, "in_progress", nil)
	s.output = append(s.output, item)
	return append(events, responses.ResponseStreamEventUnion{Type: "response.output_item.added", SequenceNumber: s.nextSeq(), OutputIndex: int64(s.messageIndex), Item: item})
}

func (s *ChatCompletionsStreamState) appendReasoning(events []responses.ResponseStreamEventUnion, text string) []responses.ResponseStreamEventUnion {
	if text == "" {
		return events
	}
	if !s.reasoningOpen {
		s.reasoningOpen = true
		s.reasoningIndex = len(s.output)
		item := reasoningItem(reasoningID(s.CompletionID, s.reasoningIndex), "")
		s.output = append(s.output, item)
		events = append(events, responses.ResponseStreamEventUnion{Type: "response.output_item.added", SequenceNumber: s.nextSeq(), OutputIndex: int64(s.reasoningIndex), Item: item})
	}
	s.reasoningBuf.WriteString(text)
	return append(events, s.reasoningEvent("response.reasoning_text.delta", "delta", text))
}

func (s *ChatCompletionsStreamState) closeReasoning(events []responses.ResponseStreamEventUnion) []responses.ResponseStreamEventUnion {
	if !s.reasoningOpen {
		return events
	}
	s.reasoningOpen = false
	text := s.reasoningBuf.String()
	s.reasoningBuf.Reset()
	item := reasoningItem(reasoningID(s.CompletionID, s.reasoningIndex), text)
	s.output[s.reasoningIndex] = item
	return append(events, s.reasoningEvent("response.reasoning_text.done", "text", text),
		responses.ResponseStreamEventUnion{Type: "response.output_item.done", SequenceNumber: s.nextSeq(), OutputIndex: int64(s.reasoningIndex), Item: item})
}

func (s *ChatCompletionsStreamState) reasoningEvent(kind, key, text string) responses.ResponseStreamEventUnion {
	return rawEvent(map[string]any{"type": kind, "sequence_number": s.nextSeq(), "item_id": reasoningID(s.CompletionID, s.reasoningIndex),
		"output_index": s.reasoningIndex, "content_index": 0, key: text})
}
