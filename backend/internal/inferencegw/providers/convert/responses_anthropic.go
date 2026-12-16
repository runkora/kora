package convert

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/runkora/kora/backend/internal/inferencegw"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared/constant"
)

const blockTypeToolUse = "tool_use"

// SDK output unions need RawJSON for the wire and for AsFunctionCall. Build
// just the active variant. In particular, Codex rejects empty phase and
// namespace values and requires a content array even before the first delta.
func outputItem(fields map[string]any) responses.ResponseOutputItemUnion {
	b, err := json.Marshal(fields)
	if err != nil {
		panic(fmt.Sprintf("encode output item: %v", err))
	}
	var item responses.ResponseOutputItemUnion
	if err := json.Unmarshal(b, &item); err != nil {
		panic(fmt.Sprintf("decode output item: %v", err))
	}
	return item
}

func functionItem(id, callID, namespace, name, args, status string) responses.ResponseOutputItemUnion {
	fields := map[string]any{"type": "function_call", "id": id, "call_id": callID, "name": name, "arguments": args, "status": status}
	if namespace != "" {
		fields["namespace"] = namespace
	}
	return outputItem(fields)
}

func newFunctionCallItem(id, callID, namespace, name, arguments string) responses.ResponseOutputItemUnion {
	if !json.Valid([]byte(arguments)) || !strings.HasPrefix(strings.TrimSpace(arguments), "{") {
		return functionItem(id, callID, namespace, name, arguments, "incomplete")
	}
	return functionItem(id, callID, namespace, name, arguments, "completed")
}

func newInProgressFunctionCallItem(id, callID, namespace, name string) responses.ResponseOutputItemUnion {
	return functionItem(id, callID, namespace, name, "", "in_progress")
}

func newMessageItem(id, status string, content []responses.ResponseOutputMessageContentUnion) responses.ResponseOutputItemUnion {
	parts := make([]map[string]any, 0, len(content))
	for _, part := range content {
		if part.Type == "refusal" {
			parts = append(parts, map[string]any{"type": "refusal", "refusal": part.Refusal})
			continue
		}
		parts = append(parts, map[string]any{"type": "output_text", "text": part.Text, "annotations": []any{}})
	}
	return outputItem(map[string]any{"type": "message", "role": "assistant", "id": id, "content": parts, "status": status})
}

func newOutputTextContent(text string) responses.ResponseOutputMessageContentUnion {
	return responses.ResponseOutputMessageContentUnion{Type: "output_text", Text: text}
}

// ResponsesParamsToAnthropicParams translates a Responses API request to an
// Anthropic MessageNewParams. Used by the AnthropicResponsesBridge to route
// Claude models through the Anthropic Messages API when the client is using
// the Responses API wire format.
//
// Translation contract (see docs/adr/2026-05-03-embeddings-and-responses-api-endpoints.md "Bridge Limitations"):
//   - PreviousResponseID is not supported and is rejected as INVALID_REQUEST.
//   - max_output_tokens, when set, is forwarded verbatim. When the client
//     omits it, the bridge falls back to the model's documented maximum
//     output (see AnthropicModelMaxOutputTokens) rather than imposing an
//     arbitrary cap — coding agents routinely emit long structured outputs
//     and a silent cap is a debugging trap.
//   - system / developer role messages are hoisted into params.System (the
//     Anthropic native location) rather than appended as user turns.
//   - function-call and function-call-output input items are translated to
//     Anthropic tool_use / tool_result blocks so multi-turn agentic flows
//     (e.g. Codex) work end-to-end.
//   - Custom function tools (params.Tools.OfFunction) are translated; built-in
//     Responses tools (file_search, web_search, code_interpreter, mcp, …) are
//     dropped — Anthropic does not host them.
//   - Input items of types other than easy_input_message / message /
//     function_call / function_call_output are skipped.
func ResponsesParamsToAnthropicParams(params responses.ResponseNewParams) (anthropic.MessageNewParams, error) {
	if params.PreviousResponseID.Valid() {
		return anthropic.MessageNewParams{}, &TranslationError{
			Message: "previous_response_id is not supported via the Anthropic bridge; " +
				"inline conversation history in the Input field instead",
		}
	}

	if err := validateResponses(&params); err != nil {
		return anthropic.MessageNewParams{}, err
	}
	maxTokens := params.MaxOutputTokens.Value
	if !params.MaxOutputTokens.Valid() {
		maxTokens, _ = AnthropicModelMaxOutputTokens(params.Model)
	}

	msgs, systemFromInput, err := responsesInputToAnthropicMessages(params.Input)
	if err != nil {
		return anthropic.MessageNewParams{}, err
	}

	// Instructions always precede any system blocks extracted from the input.
	var system []anthropic.TextBlockParam
	if params.Instructions.Valid() {
		system = append(system, anthropic.TextBlockParam{Text: params.Instructions.Value})
	}
	system = append(system, systemFromInput...)

	out := anthropic.MessageNewParams{
		Model:      params.Model,
		MaxTokens:  maxTokens,
		Messages:   msgs,
		System:     system,
		Tools:      convertResponsesToolsToAnthropic(params.Tools),
		ToolChoice: anthropicToolChoice(params.ToolChoice),
	}
	if params.Temperature.Valid() {
		out.Temperature = anthropic.Float(params.Temperature.Value)
	}
	if params.TopP.Valid() {
		out.TopP = anthropic.Float(params.TopP.Value)
	}
	var schema map[string]any
	if f := params.Text.Format.OfJSONSchema; f != nil {
		schema = f.Schema
	}
	messageControls(&out, params.ParallelToolCalls, string(params.Reasoning.Effort), schema)
	applyPromptCaching(&out)
	return out, nil
}

// anthropicToolChoice translates a Responses API tool_choice to the Anthropic
// ToolChoiceUnionParam. "required" maps to Anthropic's "any" — both mean "must
// call some tool". Hosted/MCP variants are not representable and are ignored.
func anthropicToolChoice(tc responses.ResponseNewParamsToolChoiceUnion) anthropic.ToolChoiceUnionParam {
	if fn := tc.OfFunctionTool; fn != nil {
		return anthropic.ToolChoiceUnionParam{OfTool: &anthropic.ToolChoiceToolParam{Name: fn.Name}}
	}
	switch tc.OfToolChoiceMode.Value {
	case responses.ToolChoiceOptionsNone:
		return anthropic.ToolChoiceUnionParam{OfNone: &anthropic.ToolChoiceNoneParam{}}
	case responses.ToolChoiceOptionsRequired:
		return anthropic.ToolChoiceUnionParam{OfAny: &anthropic.ToolChoiceAnyParam{}}
	case responses.ToolChoiceOptionsAuto:
		return anthropic.ToolChoiceUnionParam{OfAuto: &anthropic.ToolChoiceAutoParam{}}
	}
	return anthropic.ToolChoiceUnionParam{}
}

// responsesInputToAnthropicMessages translates the Responses API Input union
// into Anthropic MessageParams plus any system blocks extracted from
// system/developer-role input items. System blocks are returned separately so
// the caller can merge them with the system blocks derived from
// params.Instructions.
func responsesInputToAnthropicMessages(input responses.ResponseNewParamsInputUnion) ([]anthropic.MessageParam, []anthropic.TextBlockParam, error) {
	if input.OfString.Valid() {
		return []anthropic.MessageParam{
			anthropic.NewUserMessage(anthropic.NewTextBlock(input.OfString.Value)),
		}, nil, nil
	}
	if len(input.OfInputItemList) > 0 {
		return convertResponsesItems(input.OfInputItemList)
	}
	return nil, nil, nil
}

// convertResponsesItems walks the Responses input item list and produces an
// Anthropic message sequence. Adjacent assistant function calls and the
// following user function-call-outputs are coalesced into single assistant /
// user messages so the Anthropic API sees the canonical
// (assistant{tool_use}, user{tool_result}, …) shape.
func convertResponsesItems(items []responses.ResponseInputItemUnionParam) ([]anthropic.MessageParam, []anthropic.TextBlockParam, error) {
	var (
		msgs           []anthropic.MessageParam
		systemBlocks   []anthropic.TextBlockParam
		pendingTool    []anthropic.ContentBlockParamUnion // assistant tool_use blocks awaiting flush
		pendingResults []anthropic.ContentBlockParamUnion // user tool_result blocks awaiting flush
	)
	flushPendingTool := func() {
		if len(pendingTool) > 0 {
			msgs = append(msgs, anthropic.NewAssistantMessage(pendingTool...))
			pendingTool = nil
		}
	}
	flushPendingResults := func() {
		if len(pendingResults) > 0 {
			msgs = append(msgs, anthropic.NewUserMessage(pendingResults...))
			pendingResults = nil
		}
	}

	for _, item := range items {
		switch {
		case item.OfMessage != nil || item.OfInputMessage != nil || item.OfOutputMessage != nil:
			flushPendingTool()
			flushPendingResults()
			msg, sys := historyMessage(item)
			if sys != "" {
				systemBlocks = append(systemBlocks, anthropic.TextBlockParam{Text: sys})
			}
			if msg != nil {
				msgs = append(msgs, *msg)
			}
		case item.OfFunctionCall != nil:
			flushPendingResults()
			fc := item.OfFunctionCall
			input, err := functionInput(fc)
			if err != nil {
				return nil, nil, err
			}
			pendingTool = append(pendingTool, anthropic.NewToolUseBlock(fc.CallID, input, joinToolName(fc.Namespace.Value, fc.Name)))

		case item.OfFunctionCallOutput != nil:
			flushPendingTool()
			fco := item.OfFunctionCallOutput
			result, err := messageToolResult(fco)
			if err != nil {
				return nil, nil, err
			}
			pendingResults = append(pendingResults, result)
		}
	}
	flushPendingTool()
	flushPendingResults()
	return msgs, systemBlocks, nil
}

// easyMessageSystemText returns the text content of an EasyInputMessageParam
// when its role is system or developer; otherwise returns "".
func easyMessageSystemText(m *responses.EasyInputMessageParam) string {
	if m.Role != responses.EasyInputMessageRoleSystem && m.Role != responses.EasyInputMessageRoleDeveloper {
		return ""
	}
	return extractEasyMessageText(m)
}

// inputMessageSystemText returns the text content of a
// ResponseInputItemMessageParam when its role is system or developer.
func inputMessageSystemText(m *responses.ResponseInputItemMessageParam) string {
	if m.Role != "system" && m.Role != "developer" {
		return ""
	}
	return extractContentListText(m.Content)
}

// convertEasyMessage converts a non-system EasyInputMessageParam to an
// Anthropic MessageParam. System / developer messages are handled separately
// by the caller (hoisted into params.System).
func convertEasyMessage(m *responses.EasyInputMessageParam) *anthropic.MessageParam {
	blocks := extractEasyMessageBlocks(m)
	if len(blocks) == 0 {
		return nil
	}
	switch m.Role {
	case responses.EasyInputMessageRoleUser:
		msg := anthropic.NewUserMessage(blocks...)
		return &msg
	case responses.EasyInputMessageRoleAssistant:
		msg := anthropic.NewAssistantMessage(blocks...)
		return &msg
	}
	return nil
}

// convertInputMessageParam converts a non-system ResponseInputItemMessageParam
// to an Anthropic MessageParam.
func convertInputMessageParam(m *responses.ResponseInputItemMessageParam) *anthropic.MessageParam {
	blocks := extractContentBlocks(m.Content)
	if len(blocks) == 0 {
		return nil
	}
	switch m.Role {
	case "user":
		msg := anthropic.NewUserMessage(blocks...)
		return &msg
	case "assistant":
		msg := anthropic.NewAssistantMessage(blocks...)
		return &msg
	}
	return nil
}

// extractEasyMessageBlocks returns Anthropic content blocks for a
// EasyInputMessageParam, preserving text and image parts.
func extractEasyMessageBlocks(m *responses.EasyInputMessageParam) []anthropic.ContentBlockParamUnion {
	if m.Content.OfString.Valid() {
		return []anthropic.ContentBlockParamUnion{anthropic.NewTextBlock(m.Content.OfString.Value)}
	}
	return extractContentBlocks(m.Content.OfInputItemContentList)
}

// extractContentBlocks converts a Responses API content list to Anthropic
// content blocks. Text parts become text blocks; image parts become image
// blocks (URL or base64 data URI). File-ID-only images and file attachments
// have no Anthropic equivalent and are silently skipped.
func extractContentBlocks(parts responses.ResponseInputMessageContentListParam) []anthropic.ContentBlockParamUnion {
	blocks := make([]anthropic.ContentBlockParamUnion, 0, len(parts))
	for _, part := range parts {
		switch {
		case part.OfInputText != nil:
			blocks = append(blocks, anthropic.NewTextBlock(part.OfInputText.Text))
		case part.OfInputImage != nil:
			if b := responseImageToAnthropicBlock(part.OfInputImage); b != nil {
				blocks = append(blocks, *b)
			}
		}
	}
	return blocks
}

// responseImageToAnthropicBlock converts a Responses API image input to an
// Anthropic image block. Returns nil for file-ID-only images (no Anthropic
// equivalent) and for non-base64 data URIs.
func responseImageToAnthropicBlock(img *responses.ResponseInputImageParam) *anthropic.ContentBlockParamUnion {
	if !img.ImageURL.Valid() {
		return nil
	}
	url := img.ImageURL.Value
	if strings.HasPrefix(url, "data:") {
		mediaType, data, ok := parseDataURI(url)
		if !ok {
			return nil
		}
		b := anthropic.NewImageBlockBase64(mediaType, data)
		return &b
	}
	b := anthropic.NewImageBlock(anthropic.URLImageSourceParam{URL: url})
	return &b
}

// parseDataURI parses a data URI of the form data:[mediatype];base64,[data].
// Only base64-encoded payloads are supported; non-base64 URIs return ok=false.
func parseDataURI(s string) (mediaType, data string, ok bool) {
	s = strings.TrimPrefix(s, "data:")
	meta, data, found := strings.Cut(s, ",")
	if !found {
		return "", "", false
	}
	mimeType, encoding, hasSemi := strings.Cut(meta, ";")
	if !hasSemi || encoding != "base64" {
		return "", "", false
	}
	return mimeType, data, true
}

// extractEasyMessageText returns the plain text of an EasyInputMessageParam.
// Used for system/developer role extraction and the Chat Completions bridge.
func extractEasyMessageText(m *responses.EasyInputMessageParam) string {
	if m.Content.OfString.Valid() {
		return m.Content.OfString.Value
	}
	return extractContentListText(m.Content.OfInputItemContentList)
}

// extractContentListText concatenates only the input_text parts of a content
// list. Used for system/developer role extraction where only text is valid,
// and by the Chat Completions bridge.
func extractContentListText(parts responses.ResponseInputMessageContentListParam) string {
	var sb strings.Builder
	for _, part := range parts {
		if part.OfInputText != nil {
			sb.WriteString(part.OfInputText.Text)
		}
	}
	return sb.String()
}

// functionCallOutputText is the text of a function_call_output: the string, or the
// input_text parts of a content list joined. Codex sends MCP tool results as a list.
// ok is false for a list with no text part, such as an image alone, which would
// otherwise reach the model as an empty result.
func functionCallOutputText(out responses.ResponseInputItemFunctionCallOutputOutputUnionParam) (text string, ok bool) {
	if out.OfString.Valid() {
		return out.OfString.Value, true
	}
	var sb strings.Builder
	for _, part := range out.OfResponseFunctionCallOutputItemArray {
		if part.OfInputText != nil {
			sb.WriteString(part.OfInputText.Text)
			ok = true
		}
	}
	return sb.String(), ok
}

// convertResponsesToolsToAnthropic translates Responses API function tools to
// Anthropic ToolUnionParams. A namespace tool's functions become tools named
// joinToolName(namespace, name): Anthropic has no namespaces, and Codex puts
// MCP tools in one. Built-in tools (file_search, web_search, code_interpreter,
// mcp, …) are silently dropped — Anthropic does not host them.
func convertResponsesToolsToAnthropic(tools []responses.ToolUnionParam) []anthropic.ToolUnionParam {
	out := make([]anthropic.ToolUnionParam, 0, len(tools))
	for _, t := range tools {
		switch {
		case t.OfFunction != nil:
			fn := t.OfFunction
			out = append(out, strictTool(anthropicTool(fn.Name, fn.Description, fn.Parameters), fn.Strict))
		case t.OfNamespace != nil:
			for _, inner := range t.OfNamespace.Tools {
				if fn := inner.OfFunction; fn != nil {
					params, _ := fn.Parameters.(map[string]any)
					out = append(out, strictTool(anthropicTool(joinToolName(t.OfNamespace.Name, fn.Name), fn.Description, params), fn.Strict))
				}
			}
		}
	}
	return out
}

func anthropicTool(name string, description param.Opt[string], parameters map[string]any) anthropic.ToolUnionParam {
	return anthropic.ToolUnionParam{
		OfTool: &anthropic.ToolParam{
			Name:        name,
			Description: anthropic.String(description.Value),
			InputSchema: openAISchemaToAnthropic(parameters),
		},
	}
}

// responsesUsage builds Responses usage from Anthropic's counts. Anthropic
// reports uncached input, cache reads and cache writes as three separate
// totals; the Responses dialect follows OpenAI, where input_tokens covers every
// prompt token and input_tokens_details.cached_tokens names the cached subset
// of it. Responses has no field for cache writes, and those tokens are counted
// as ordinary input rather than dropped: the model read them either way, and a
// turn that writes its whole prompt to cache would otherwise report a handful
// of tokens. This is the client-facing shape only. Billing takes the write
// count from ResponsesResult.CacheCreationTokens and prices it separately.
func responsesUsage(uncachedInput, cacheRead, cacheWrite, output int64) responses.ResponseUsage {
	input := uncachedInput + cacheRead + cacheWrite
	return responses.ResponseUsage{
		InputTokens: input,
		InputTokensDetails: responses.ResponseUsageInputTokensDetails{
			CachedTokens: cacheRead,
		},
		OutputTokens: output,
		TotalTokens:  input + output,
	}
}

// AnthropicMessageToResponsesResponse converts a native anthropic.Message to a
// responses.Response. Used by the AnthropicResponsesBridge to return Claude
// responses in the Responses API wire format. Tool-use blocks are emitted as
// function_call output items so the streaming and non-streaming paths produce
// equivalent shapes for tool calls.
func AnthropicMessageToResponsesResponse(msg *anthropic.Message, names ToolNames) *responses.Response {
	status, details := responseFinish(string(msg.StopReason))
	var text strings.Builder
	var output []responses.ResponseOutputItemUnion
	flush := func() {
		if text.Len() == 0 {
			return
		}
		itemID := messageItemID(msg.ID, len(output))
		output = append(output, newMessageItem(itemID, string(status), []responses.ResponseOutputMessageContentUnion{newOutputTextContent(text.String())}))
		text.Reset()
	}
	for _, block := range msg.Content {
		switch block.Type {
		case "text":
			text.WriteString(block.Text)
		case blockTypeToolUse:
			flush()
			namespace, name := names.split(block.Name)
			output = append(output, newFunctionCallItem(block.ID, block.ID, namespace, name, string(block.Input)))
		}
	}
	flush()
	return &responses.Response{
		ID:                msg.ID,
		Object:            constant.Response("response"),
		Model:             msg.Model,
		Status:            status,
		IncompleteDetails: details,
		Output:            output,
		Usage:             responsesUsage(msg.Usage.InputTokens, msg.Usage.CacheReadInputTokens, msg.Usage.CacheCreationInputTokens, msg.Usage.OutputTokens),
	}
}

func messageItemID(id string, index int) string {
	if index == 0 {
		return id
	}
	return fmt.Sprintf("%s_%d", id, index)
}

// AnthropicResponsesStreamState holds inter-event state for translating a
// sequence of Anthropic SSE events into Responses API stream events.
// Create one per stream with NewAnthropicResponsesStreamState.
type AnthropicResponsesStreamState struct {
	MessageID         string
	Model             string
	textBuf           strings.Builder
	toolUses          map[int64]*pendingToolUse // anthropic block index → accumulated tool_use
	output            []responses.ResponseOutputItemUnion
	itemID            string
	seqNum            int64
	usage             anthropic.Usage
	stopReason        string
	messageIndex      int64
	sentMsgOutputItem bool // whether response.output_item.added (message) was emitted
	names             ToolNames
}

// pendingToolUse accumulates a tool_use block across content_block_start /
// content_block_delta events.
type pendingToolUse struct {
	index    int64
	id       string
	name     string
	inputBuf strings.Builder
}

// NewAnthropicResponsesStreamState initializes state for a new stream.
func NewAnthropicResponsesStreamState(names ToolNames) *AnthropicResponsesStreamState {
	return &AnthropicResponsesStreamState{toolUses: map[int64]*pendingToolUse{}, names: names}
}

// CacheWriteTokens reports what the turn wrote to cache. Responses usage has no
// field for it, so the bridge hands it to billing beside the stream.
func (s *AnthropicResponsesStreamState) CacheWriteTokens() int64 {
	return s.usage.CacheCreationInputTokens
}

func (s *AnthropicResponsesStreamState) nextSeq() int64 {
	s.seqNum++
	return s.seqNum
}

func (s *AnthropicResponsesStreamState) partialResponse() responses.Response {
	return responses.Response{
		ID:     s.MessageID,
		Object: constant.Response("response"),
		Model:  s.Model,
		Status: "in_progress",
	}
}

// AnthropicEventToResponsesEvents translates one Anthropic stream event into
// zero or more Responses API stream events. The caller must process events in
// order; state carries context across events within the same stream.
//
// Event mapping mirrors the OpenAI Responses API spec:
//   - message output items are emitted lazily — only when a text block appears.
//   - each tool_use block emits its own output_item.added / arguments.delta /
//     arguments.done / output_item.done events inline.
func AnthropicEventToResponsesEvents(event anthropic.MessageStreamEventUnion, s *AnthropicResponsesStreamState) []responses.ResponseStreamEventUnion {
	switch event.Type {
	case "message_start":
		s.MessageID = event.Message.ID
		s.Model = event.Message.Model
		s.usage = event.Message.Usage
		r := s.partialResponse()
		return []responses.ResponseStreamEventUnion{
			{Type: "response.created", SequenceNumber: s.nextSeq(), Response: r},
			{Type: "response.in_progress", SequenceNumber: s.nextSeq(), Response: r},
		}
	case "content_block_start":
		return s.handleContentBlockStart(event)
	case "content_block_delta":
		return s.handleContentBlockDelta(event)
	case "content_block_stop":
		return s.handleContentBlockStop(event)
	case "message_delta":
		inferencegw.MergeMessageUsage(&s.usage, event.Usage)
		s.stopReason = string(event.Delta.StopReason)
		return nil
	case "message_stop":
		return s.handleMessageStop()
	}
	return nil
}

func (s *AnthropicResponsesStreamState) handleContentBlockStart(event anthropic.MessageStreamEventUnion) []responses.ResponseStreamEventUnion {
	switch event.ContentBlock.Type {
	case "text":
		if !s.sentMsgOutputItem {
			s.messageIndex = int64(len(s.output))
			s.itemID = messageItemID(s.MessageID, len(s.output))
			s.sentMsgOutputItem = true
			return []responses.ResponseStreamEventUnion{
				{
					Type:           "response.output_item.added",
					SequenceNumber: s.nextSeq(),
					OutputIndex:    s.messageIndex,
					Item:           newMessageItem(s.itemID, "in_progress", nil),
				},
				{
					Type:           "response.content_part.added",
					SequenceNumber: s.nextSeq(),
					ItemID:         s.itemID,
					OutputIndex:    s.messageIndex,
					ContentIndex:   0,
				},
			}
		}
	case blockTypeToolUse:
		events := s.finishText("completed")
		t := &pendingToolUse{index: int64(len(s.output)), id: event.ContentBlock.ID, name: event.ContentBlock.Name}
		s.toolUses[event.Index] = t
		item := s.inProgressToolItem(t.id, t.name)
		s.output = append(s.output, item)
		return append(events, responses.ResponseStreamEventUnion{Type: "response.output_item.added", SequenceNumber: s.nextSeq(), OutputIndex: t.index, Item: item})
	}
	return nil
}

func (s *AnthropicResponsesStreamState) inProgressToolItem(id, anthropicName string) responses.ResponseOutputItemUnion {
	namespace, name := s.names.split(anthropicName)
	return newInProgressFunctionCallItem(id, id, namespace, name)
}

func (s *AnthropicResponsesStreamState) handleContentBlockDelta(event anthropic.MessageStreamEventUnion) []responses.ResponseStreamEventUnion {
	switch event.Delta.Type {
	case "text_delta":
		s.textBuf.WriteString(event.Delta.Text)
		return []responses.ResponseStreamEventUnion{
			{
				Type:           "response.output_text.delta",
				SequenceNumber: s.nextSeq(),
				ItemID:         s.itemID,
				OutputIndex:    s.messageIndex,
				ContentIndex:   0,
				Text:           event.Delta.Text,
			},
		}
	case "input_json_delta":
		if t, ok := s.toolUses[event.Index]; ok {
			t.inputBuf.WriteString(event.Delta.PartialJSON)
			outputIdx := t.index
			return []responses.ResponseStreamEventUnion{
				{
					Type:           "response.function_call_arguments.delta",
					SequenceNumber: s.nextSeq(),
					ItemID:         t.id,
					OutputIndex:    outputIdx,
					Arguments:      event.Delta.PartialJSON,
				},
			}
		}
	}
	return nil
}

func (s *AnthropicResponsesStreamState) handleContentBlockStop(event anthropic.MessageStreamEventUnion) []responses.ResponseStreamEventUnion {
	t, ok := s.toolUses[event.Index]
	if !ok {
		return nil
	}
	args := t.inputBuf.String()
	if args == "" {
		args = "{}"
	}
	outputIdx := t.index
	namespace, name := s.names.split(t.name)
	completed := newFunctionCallItem(t.id, t.id, namespace, name, args)
	s.output[outputIdx] = completed
	delete(s.toolUses, event.Index)
	return []responses.ResponseStreamEventUnion{
		{
			Type:           "response.function_call_arguments.done",
			SequenceNumber: s.nextSeq(),
			ItemID:         t.id,
			OutputIndex:    outputIdx,
			Arguments:      args,
		},
		{
			Type:           "response.output_item.done",
			SequenceNumber: s.nextSeq(),
			OutputIndex:    outputIdx,
			Item:           completed,
		},
	}
}

func (s *AnthropicResponsesStreamState) finishText(status string) []responses.ResponseStreamEventUnion {
	if !s.sentMsgOutputItem {
		return nil
	}
	text := s.textBuf.String()
	s.textBuf.Reset()
	s.sentMsgOutputItem = false
	item := newMessageItem(s.itemID, status, []responses.ResponseOutputMessageContentUnion{newOutputTextContent(text)})
	s.output = append(s.output, item)
	return []responses.ResponseStreamEventUnion{
		{Type: "response.output_text.done", SequenceNumber: s.nextSeq(), ItemID: s.itemID, OutputIndex: s.messageIndex, Text: text},
		{Type: "response.content_part.done", SequenceNumber: s.nextSeq(), ItemID: s.itemID, OutputIndex: s.messageIndex, Text: text},
		{Type: "response.output_item.done", SequenceNumber: s.nextSeq(), OutputIndex: s.messageIndex, Item: item},
	}
}

func (s *AnthropicResponsesStreamState) handleMessageStop() []responses.ResponseStreamEventUnion {
	status, details := responseFinish(s.stopReason)
	events := s.finishText(string(status))
	completedResp := responses.Response{
		ID:                s.MessageID,
		Object:            constant.Response("response"),
		Model:             s.Model,
		Status:            status,
		IncompleteDetails: details,
		Output:            s.output,
		Usage:             responsesUsage(s.usage.InputTokens, s.usage.CacheReadInputTokens, s.usage.CacheCreationInputTokens, s.usage.OutputTokens),
	}
	events = append(events, responses.ResponseStreamEventUnion{
		Type:           "response." + string(status),
		SequenceNumber: s.nextSeq(),
		Response:       completedResp,
	})
	return events
}

// responseFinish keeps the event, response and message statuses in sync.
func responseFinish(reason string) (responses.ResponseStatus, responses.ResponseIncompleteDetails) {
	switch reason {
	case "length", "max_tokens", "model_context_window_exceeded":
		return "incomplete", responses.ResponseIncompleteDetails{Reason: "max_output_tokens"}
	case "content_filter", "refusal":
		return "incomplete", responses.ResponseIncompleteDetails{Reason: "content_filter"}
	default:
		return "completed", responses.ResponseIncompleteDetails{}
	}
}

func functionInput(fc *responses.ResponseFunctionToolCallParam) (map[string]any, error) {
	input := map[string]any{}
	if fc.Arguments != "" {
		var parsed map[string]any
		if err := decodeArguments(fc.Arguments, &parsed); err != nil {
			return nil, &TranslationError{
				Message: fmt.Sprintf("function_call %q has invalid JSON arguments: %s", fc.Name, err.Error()),
			}
		}
		input = parsed
	}
	return input, nil
}

func historyMessage(item responses.ResponseInputItemUnionParam) (*anthropic.MessageParam, string) {
	if m := item.OfMessage; m != nil {
		if sys := easyMessageSystemText(m); sys != "" {
			return nil, sys
		}
		return convertEasyMessage(m), ""
	}
	if m := item.OfInputMessage; m != nil {
		if sys := inputMessageSystemText(m); sys != "" {
			return nil, sys
		}
		return convertInputMessageParam(m), ""
	}
	if text := outputHistory(item.OfOutputMessage); text != "" {
		msg := anthropic.NewAssistantMessage(anthropic.NewTextBlock(text))
		return &msg, ""
	}
	return nil, ""
}
