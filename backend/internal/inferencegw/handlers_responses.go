package inferencegw

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/openai/openai-go/v3/responses"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// ─── Request envelope ────────────────────────────────────────────────────────

// responsesEnvelope wraps responses.ResponseNewParams to additionally capture
// the stream boolean. ResponseNewParams is an outbound SDK type that has no
// Stream field (streaming is selected via request options, not a body param);
// we extract "stream" from the same raw bytes via a custom UnmarshalJSON.
type responsesEnvelope struct {
	rawInputCount int
	Params        responses.ResponseNewParams
	Stream        bool
}

// knownToolTypes is the set of "type" values that the openai-go SDK's
// ToolUnionParam discriminator recognizes. Any tool whose "type" is not in
// this set will cause apijson.UnmarshalRoot to fail silently and drop the
// entire Tools slice rather than skipping the single unrecognized item.
//
// When upgrading github.com/openai/openai-go/v3, review this list against
// the discriminator registration in:
//
//	responses/response.go — func init() { apijson.RegisterUnion[ToolUnionParam](...) }
var knownToolTypes = map[string]bool{
	// Present in v1.12.0
	"function":                      true,
	"file_search":                   true,
	"web_search_preview":            true,
	"web_search_preview_2025_03_11": true,
	"computer_use_preview":          true,
	"mcp":                           true,
	"code_interpreter":              true,
	"image_generation":              true,
	"local_shell":                   true,
	// Added in v3.x
	"namespace":             true, // v3.25.0 — Codex CLI multi_agent_v1
	"web_search":            true, // v3.0.0  — Codex CLI web search tool
	"web_search_2025_08_26": true, // v3.x
	"tool_search":           true, // v3.25.0
	"computer":              true, // v3.25.0
	// Added in v3.55.0
	"shell":                     true, // Codex CLI shell tool
	"apply_patch":               true, // Codex CLI patch tool
	"custom":                    true,
	"programmatic_tool_calling": true,
}

// droppedTool records the name and type of a tool that was removed by sanitizeTools.
type droppedTool struct {
	Name string
	Type string
}

// sanitizeTools returns a copy of b with any tool whose "type" is not in
// knownToolTypes removed from the "tools" array, plus a slice describing each
// dropped tool. If the body has no "tools" key, or all tools are recognized,
// the original bytes and an empty slice are returned unchanged.
func sanitizeTools(b []byte) ([]byte, []droppedTool) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return b, nil
	}
	toolsRaw, ok := raw["tools"]
	if !ok {
		return b, nil
	}
	var rawTools []json.RawMessage
	if err := json.Unmarshal(toolsRaw, &rawTools); err != nil {
		return b, nil
	}

	kept := make([]json.RawMessage, 0)
	var dropped []droppedTool
	for _, rt := range rawTools {
		var probe struct {
			Name string `json:"name"`
			Type string `json:"type"`
		}
		if err := json.Unmarshal(rt, &probe); err != nil || !knownToolTypes[probe.Type] {
			dropped = append(dropped, droppedTool{Name: probe.Name, Type: probe.Type})
			continue
		}
		kept = append(kept, rt)
	}
	if len(dropped) == 0 {
		return b, nil
	}

	filteredTools, err := json.Marshal(kept)
	if err != nil {
		return b, nil
	}
	raw["tools"] = filteredTools
	sanitized, err := json.Marshal(raw)
	if err != nil {
		return b, nil
	}
	return sanitized, dropped
}

// sanitizeInputItems returns a copy of b where any "input" array element that
// has a "role" but no "type" has "type":"message" added. The OpenAI Responses
// API accepts message items without "type" (the "easy input message" shape
// used by ai-sdk/OpenCode), but the openai-go SDK's apijson discriminator for
// ResponseInputItemUnionParam is keyed on "type" and drops the *entire* input
// array — not just the unrecognized item — when it can't classify one element.
// Backfilling "type":"message" here mirrors sanitizeTools' role: patch the
// wire shape before the SDK ever sees it. If the body has no "input" key, or
// "input" is not an array (e.g. a plain string), the original bytes are
// returned unchanged.
func sanitizeInputItems(b []byte) []byte {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return b
	}
	inputRaw, ok := raw["input"]
	if !ok {
		return b
	}
	var rawItems []json.RawMessage
	if err := json.Unmarshal(inputRaw, &rawItems); err != nil {
		return b
	}

	changed := false
	for i, ri := range rawItems {
		var probe struct {
			Role string `json:"role"`
			Type string `json:"type"`
		}
		if err := json.Unmarshal(ri, &probe); err != nil || probe.Role == "" || probe.Type != "" {
			continue
		}
		var item map[string]json.RawMessage
		if err := json.Unmarshal(ri, &item); err != nil {
			continue
		}
		item["type"] = json.RawMessage(`"message"`)
		patched, err := json.Marshal(item)
		if err != nil {
			continue
		}
		rawItems[i] = patched
		changed = true
	}
	if !changed {
		return b
	}

	patchedInput, err := json.Marshal(rawItems)
	if err != nil {
		return b
	}
	raw["input"] = patchedInput
	sanitized, err := json.Marshal(raw)
	if err != nil {
		return b
	}
	return sanitized
}

// Codex replays assistant output as type=message. The SDK can choose its
// easy-input variant for this discriminator and leave output_text untyped.
// Resolve the ambiguous variant from the original JSON, preserving the phase,
// id, status and individual blocks for native calls and translated history.
func restoreOutputHistory(raw []json.RawMessage, items responses.ResponseInputParam) {
	if len(items) != len(raw) {
		return
	}
	for i := range items {
		m := items[i].OfMessage
		if m == nil || m.Role != "assistant" || len(m.Content.OfInputItemContentList) == 0 {
			continue
		}
		var output responses.ResponseOutputMessageParam
		if err := json.Unmarshal(raw[i], &output); err != nil || len(output.Content) != len(m.Content.OfInputItemContentList) {
			continue
		}
		if allOutputParts(output.Content) {
			items[i] = responses.ResponseInputItemUnionParam{OfOutputMessage: &output}
		}
	}
}
func allOutputParts(parts []responses.ResponseOutputMessageContentUnionParam) bool {
	for _, p := range parts {
		if p.OfOutputText == nil && p.OfRefusal == nil {
			return false
		}
	}
	return true
}

func (e *responsesEnvelope) UnmarshalJSON(b []byte) error {
	if err := e.Params.UnmarshalJSON(b); err != nil {
		return err
	}
	var raw struct {
		Stream bool            `json:"stream"`
		Input  json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return fmt.Errorf("decode stream flag: %w", err)
	}
	e.Stream = raw.Stream
	e.rawInputCount = 0
	if input := bytes.TrimSpace(raw.Input); len(input) > 0 && input[0] == '[' {
		var items []json.RawMessage
		if err := json.Unmarshal(input, &items); err != nil {
			return fmt.Errorf("decode response items: %w", err)
		}
		e.rawInputCount = len(items)
		restoreOutputHistory(items, e.Params.Input.OfInputItemList)
	}
	return nil
}

// fixResponseOutputItems replaces the "output" array in a marshaled JSON map
// with correctly-serialized items. ResponseOutputItemUnion has no MarshalJSON,
// so encoding/json produces malformed JSON for synthesized items (e.g. the
// Arguments field of function_call items serializes as an object instead of a
// plain string). Items constructed via newFunctionCallItem have JSON.raw
// populated; RawJSON() returns the correct bytes for those items.
func fixResponseOutputItems(m map[string]json.RawMessage, output []responses.ResponseOutputItemUnion) error {
	if len(output) == 0 {
		return nil
	}
	items := make([]json.RawMessage, len(output))
	for i, item := range output {
		if rj := item.RawJSON(); rj != "" {
			items[i] = json.RawMessage(rj)
		} else {
			b, err := json.Marshal(item)
			if err != nil {
				return err
			}
			items[i] = b
		}
	}
	fixed, err := json.Marshal(items)
	if err != nil {
		return err
	}
	m["output"] = fixed
	return nil
}

// marshalResponsesResponse produces wire-compatible JSON for a *responses.Response
// synthesized by one of the kora bridges. responses.Response has no MarshalJSON,
// so encoding/json dumps all zero-value fields producing massively bloated output.
// This function emits only the fields Codex CLI actually reads.
func marshalResponsesResponse(resp *responses.Response) ([]byte, error) {
	// Native responses can contain provider fields and output variants that
	// the SDK does not know how to marshal. Preserve the original envelope.
	if raw := resp.RawJSON(); raw != "" {
		return []byte(raw), nil
	}
	m := map[string]json.RawMessage{
		"id":     mustMarshal(resp.ID),
		"object": mustMarshal(string(resp.Object)),
		"model":  mustMarshal(resp.Model),
		"status": mustMarshal(string(resp.Status)),
	}

	if reason := resp.IncompleteDetails.Reason; reason != "" {
		m["incomplete_details"] = mustMarshal(map[string]string{"reason": reason})
	}

	// Output items — only present when there are actual output items.
	if len(resp.Output) > 0 {
		if err := fixResponseOutputItems(m, resp.Output); err != nil {
			return nil, err
		}
	}

	// Usage — only include when non-zero (i.e. the final response.completed).
	if resp.Usage.TotalTokens > 0 {
		usageBytes, err := json.Marshal(map[string]any{
			"input_tokens":  resp.Usage.InputTokens,
			"output_tokens": resp.Usage.OutputTokens,
			"total_tokens":  resp.Usage.TotalTokens,
			"input_tokens_details": map[string]any{
				"cached_tokens": resp.Usage.InputTokensDetails.CachedTokens,
			},
			"output_tokens_details": map[string]any{
				"reasoning_tokens": resp.Usage.OutputTokensDetails.ReasoningTokens,
			},
		})
		if err != nil {
			return nil, err
		}
		m["usage"] = usageBytes
	}

	return json.Marshal(m)
}

// marshalResponsesEvent produces wire-compatible JSON for a synthesized
// ResponseStreamEventUnion. ResponseStreamEventUnion is a flat struct holding
// all possible event fields — encoding/json would dump every zero-value field
// producing massively bloated frames that break Codex CLI's SSE parser.
// This function constructs the JSON manually, emitting only the fields that
// are actually populated for the given event type.
func marshalResponsesEvent(ev responses.ResponseStreamEventUnion) ([]byte, error) {
	m := make(map[string]json.RawMessage, 8)

	// Fields present on every event.
	m["type"] = mustMarshal(ev.Type)
	m["sequence_number"] = mustMarshal(ev.SequenceNumber)

	if err := marshalResponsesEventFields(ev, m); err != nil {
		return nil, err
	}
	return json.Marshal(m)
}

// marshalResponsesEventFields populates the event-type-specific fields into m.
func marshalResponsesEventFields(ev responses.ResponseStreamEventUnion, m map[string]json.RawMessage) error {
	switch ev.Type {
	case "response.created", "response.in_progress", "response.completed",
		"response.failed", "response.incomplete":
		respBytes, err := marshalResponsesResponse(&ev.Response)
		if err != nil {
			return fmt.Errorf("marshal response field: %w", err)
		}
		m["response"] = respBytes

	case "response.output_item.added", "response.output_item.done":
		m["output_index"] = mustMarshal(ev.OutputIndex)
		if rj := ev.Item.RawJSON(); rj != "" {
			m["item"] = json.RawMessage(rj)
		} else {
			b, err := json.Marshal(ev.Item)
			if err != nil {
				return fmt.Errorf("marshal item field: %w", err)
			}
			m["item"] = b
		}

	case "response.content_part.added", "response.content_part.done", "response.refusal.delta", "response.refusal.done":
		marshalContentPart(ev, m)
	case "response.output_text.delta":
		m["item_id"] = mustMarshal(ev.ItemID)
		m["output_index"] = mustMarshal(ev.OutputIndex)
		m["content_index"] = mustMarshal(ev.ContentIndex)
		// The bridge stores the text fragment in ev.Text; wire-decoded events store it
		// in ev.Delta. The wire key is always "delta".
		deltaText := ev.Delta
		if deltaText == "" {
			deltaText = ev.Text
		}
		m["delta"] = mustMarshal(deltaText)

	case "response.output_text.done":
		m["item_id"] = mustMarshal(ev.ItemID)
		m["output_index"] = mustMarshal(ev.OutputIndex)
		m["content_index"] = mustMarshal(ev.ContentIndex)
		m["text"] = mustMarshal(ev.Text)

	case "response.function_call_arguments.delta", "response.function_call_arguments.done":
		m["item_id"] = mustMarshal(ev.ItemID)
		m["output_index"] = mustMarshal(ev.OutputIndex)
		if ev.Type == "response.function_call_arguments.delta" {
			m["delta"] = mustMarshal(ev.Arguments)
		} else {
			m["arguments"] = mustMarshal(ev.Arguments)
		}

	case "error":
		m["code"] = mustMarshal(ev.Code)
		m["message"] = mustMarshal(ev.Message)
		if ev.Param != "" {
			m["param"] = mustMarshal(ev.Param)
		}

	default:
		marshalResponsesEventScalars(ev, m)
	}
	return nil
}

// marshalResponsesEventScalars populates non-zero scalar fields for unknown
// event types to avoid omitting useful data.
func marshalResponsesEventScalars(ev responses.ResponseStreamEventUnion, m map[string]json.RawMessage) {
	if ev.ItemID != "" {
		m["item_id"] = mustMarshal(ev.ItemID)
	}
	if ev.OutputIndex != 0 {
		m["output_index"] = mustMarshal(ev.OutputIndex)
	}
	if ev.ContentIndex != 0 {
		m["content_index"] = mustMarshal(ev.ContentIndex)
	}
	if ev.Text != "" {
		m["text"] = mustMarshal(ev.Text)
	}
	if ev.Delta != "" {
		m["delta"] = mustMarshal(ev.Delta)
	}
	if ev.Arguments != "" {
		m["arguments"] = mustMarshal(ev.Arguments)
	}
}

// mustMarshal marshals v to JSON, panicking on error. Used for simple scalar
// values (string, int64) where failure is a programming error, not a runtime one.
func mustMarshal(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("mustMarshal: %v", err))
	}
	return b
}

// Inspect the wire value because the SDK can omit a future choice variant.
func optionalToolChoice(body []byte) bool {
	var raw struct {
		Choice json.RawMessage `json:"tool_choice"`
	}
	if json.Unmarshal(body, &raw) != nil {
		return false
	}
	switch string(raw.Choice) {
	case "", "null", `"auto"`, `"none"`:
		return true
	}
	return false
}

func (c *Controller) handleResponses(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	// 100 MB: responses requests may carry long multi-turn conversation histories.
	r.Body = http.MaxBytesReader(w, r.Body, 100<<20)

	bodyBytes, readErr := io.ReadAll(r.Body)
	if readErr != nil {
		// http.MaxBytesReader surfaces *http.MaxBytesError from Read, so it
		// arrives here via io.ReadAll — not from json.Unmarshal below.
		api.ErrorResponse(ctx, w, c.logger, api.ClassifyReadError(readErr), readErr)
		return
	}

	// sanitizeTools strips tool entries whose "type" is not in knownToolTypes
	// before the SDK decoder sees them. The SDK's apijson discriminator silently
	// drops the entire Tools slice when it encounters an unrecognized type, which
	// would cause zero tools to reach the model. Only log the dropped count.
	bodyBytes, dropped := sanitizeTools(bodyBytes)

	// sanitizeInputItems backfills "type":"message" onto input items that carry
	// a "role" but no "type" (the ai-sdk/OpenCode "easy input message" shape).
	// Without this, the SDK's discriminator can't classify the item and drops
	// the entire input array rather than just that element — see sanitizeInputItems.
	bodyBytes = sanitizeInputItems(bodyBytes)

	var env responsesEnvelope
	if err := json.Unmarshal(bodyBytes, &env); err != nil {
		api.ErrorResponse(ctx, w, c.logger, api.BadRequestError(api.ErrCodeInvalidJSON, "invalid request body", nil), err)
		return
	}

	// Guard against forwarding an empty input upstream: if the SDK decoded
	// fewer input items than the raw request contained, something in the
	// array couldn't be classified even after sanitizeInputItems. Reject with
	// a 400 naming the mismatch instead of silently sending an empty input.
	rawInputCount := env.rawInputCount
	if decodedCount := len(env.Params.Input.OfInputItemList); rawInputCount > 0 && decodedCount < rawInputCount {
		api.ErrorResponse(ctx, w, c.logger, api.BadRequestError("invalid_request",
			fmt.Sprintf("failed to parse %d of %d input item(s): unrecognized item shape", rawInputCount-decodedCount, rawInputCount), nil),
			fmt.Errorf("responses: input item count mismatch: raw=%d decoded=%d", rawInputCount, decodedCount))
		return
	}

	c.logger.Debug(ctx, "responses: decoded request",
		logging.Field{Key: "model", Value: env.Params.Model},
		logging.Field{Key: "tool_count", Value: len(env.Params.Tools)},
		logging.Field{Key: "input_items", Value: len(env.Params.Input.OfInputItemList)},
		logging.Field{Key: "stream", Value: env.Stream},
	)

	if len(dropped) > 0 {
		if !allowUnknownTools(ctx) || !optionalToolChoice(bodyBytes) {
			publishLosses(ctx, w)
			api.ErrorResponse(ctx, w, c.logger, api.BadRequestError("invalid_request", "unrecognized tool type, use X-Kora-Translation: best_effort only for optional tools", nil), nil)
			return
		}
		c.logger.Warn(ctx, "responses discarded optional unknown tools", logging.Field{Key: "dropped_count", Value: len(dropped)})
	}
	if env.Stream {
		c.handleResponsesStream(w, r, env.Params)
		return
	}

	resp, err := c.svc.Responses(ctx, env.Params)
	publishLosses(ctx, w)
	if err != nil {
		api.ErrorResponse(ctx, w, c.logger, inferenceErrorResponse(err), err)
		return
	}

	// Use marshalResponsesResponse instead of api.JSON: encoding/json cannot
	// correctly serialize ResponseOutputItemUnion (no MarshalJSON on the type);
	// marshalResponsesResponse fixes the output array using each item's RawJSON().
	// Wrap as json.RawMessage so api.JSON writes the pre-serialized bytes as-is.
	respBytes, err := marshalResponsesResponse(resp)
	if err != nil {
		api.ErrorResponse(ctx, w, c.logger, api.InternalError("marshal_error", "failed to marshal response", nil), err)
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, json.RawMessage(respBytes))
}

// responsesErrorEventPayload builds the payload for a Responses API "error"
// SSE event: a flat object — {"type":"error","code":...,"message":...,
// "param":...,"sequence_number":...} — matching the schema ai-sdk (OpenCode's
// runtime) validates streamed events against. seq is the sequence number to
// assign, normally one past the last event actually forwarded.
func responsesErrorEventPayload(apiErr *api.APIError, seq int64) map[string]any {
	return map[string]any{
		"type":            "error",
		"code":            apiErr.Code,
		"message":         apiErr.Message,
		"param":           nil,
		"sequence_number": seq,
	}
}

// handleResponsesStream writes a Server-Sent Events stream for the Responses API.
// Each event is emitted as "data: <json>\n\n"; the stream is terminated with
// "data: [DONE]\n\n" on success.
func (c *Controller) handleResponsesStream(
	w http.ResponseWriter,
	r *http.Request,
	params responses.ResponseNewParams,
) {
	ctx := r.Context()

	events, err := c.svc.ResponsesStream(ctx, params)
	publishLosses(ctx, w)
	if err != nil {
		api.ErrorResponse(ctx, w, c.logger, inferenceErrorResponse(err), err)
		return
	}

	c.writeResponsesSSE(ctx, w, events)
}

// streamProviderError makes sure a connector error read off a provider
// stream maps to the provider-error response carrying the provider's message.
// Connectors send their *ConnectorError unwrapped, which would otherwise fall
// through to the generic internal error and hide the message from the client.
// Any other error is returned as is, so its own sentinel mapping applies.
func streamProviderError(err error) error {
	var connErr *ConnectorError
	if errors.Is(err, ErrProviderError) || !errors.As(err, &connErr) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrProviderError, err)
}

// writeResponsesSSE forwards a Responses event channel to the client as SSE.
// Split from handleResponsesStream so the wire output can be exercised from a
// channel the test supplies.
func (c *Controller) writeResponsesSSE(ctx context.Context, w http.ResponseWriter, events <-chan ResponsesStreamResult) {
	// Peek at the first event before committing to a 200 stream. A provider
	// that fails before emitting anything is answered with the mapped HTTP
	// status and error body, so the client sees the failure instead of a
	// stream that drops.
	first, hasFirst := <-events
	if hasFirst && first.Err != nil {
		c.logger.Error(ctx, "responses stream error",
			logging.Field{Key: "error", Value: first.Err.Error()},
		)
		api.ErrorResponse(ctx, w, c.logger, inferenceErrorResponse(streamProviderError(first.Err)), first.Err)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	// lastSeq is the sequence number of the last forwarded event. An error
	// event takes the next one.
	lastSeq := int64(-1)
	if hasFirst {
		if !c.forwardResponsesResult(ctx, w, first, &lastSeq) {
			return
		}
		for result := range events {
			if !c.forwardResponsesResult(ctx, w, result, &lastSeq) {
				return
			}
		}
	}

	if _, err := fmt.Fprint(w, "data: [DONE]\n\n"); err != nil {
		c.logger.Error(ctx, "sse done write error",
			logging.Field{Key: "error", Value: err.Error()},
		)
	}
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}

// forwardResponsesResult writes one stream result to the client as an SSE
// frame and records its sequence number in lastSeq. It reports false when the
// stream must end: the result was an error, or the frame could not be written.
func (c *Controller) forwardResponsesResult(ctx context.Context, w http.ResponseWriter, result ResponsesStreamResult, lastSeq *int64) bool {
	if result.Err != nil {
		c.logger.Error(ctx, "responses stream error",
			logging.Field{Key: "error", Value: result.Err.Error()},
		)
		apiErr := inferenceErrorResponse(streamProviderError(result.Err))
		// The Responses API "error" event is a flat object, not the
		// chat-completions {"error":{...}} envelope; ai-sdk (OpenCode's
		// runtime) validates streamed events against the Responses schema
		// and raises AI_TypeValidationError on a mismatch, masking the
		// real upstream message with a client-side schema error.
		data, err := json.Marshal(responsesErrorEventPayload(apiErr, *lastSeq+1))
		if err == nil {
			_ = writeSSEFrame(w, "error", data)
		}
		return false
	}
	*lastSeq = result.Event.SequenceNumber
	// Use the provider's original JSON when available (e.g. Mantle pass-through)
	// to avoid re-serializing the SDK's union types which don't round-trip cleanly.
	data := []byte(result.Event.RawJSON())
	if len(data) == 0 {
		raw, err := marshalResponsesEvent(result.Event)
		if err != nil {
			c.logger.Error(ctx, "sse marshal error",
				logging.Field{Key: "error", Value: err.Error()},
			)
			return false
		}
		data = raw
	}
	if err := writeSSEFrame(w, result.Event.Type, data); err != nil {
		c.logger.Error(ctx, "sse write error",
			logging.Field{Key: "error", Value: err.Error()},
		)
		return false
	}
	return result.Event.Type != "response.failed" && result.Event.Type != "error"
}

// writeSSEFrame writes one named SSE event and flushes it to the client.
func writeSSEFrame(w http.ResponseWriter, eventType string, data []byte) error {
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", eventType, data); err != nil {
		return fmt.Errorf("write sse frame: %w", err)
	}
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	return nil
}

func marshalContentPart(ev responses.ResponseStreamEventUnion, m map[string]json.RawMessage) {
	m["item_id"] = mustMarshal(ev.ItemID)
	m["output_index"] = mustMarshal(ev.OutputIndex)
	m["content_index"] = mustMarshal(ev.ContentIndex)
	switch ev.Type {
	case "response.refusal.delta":
		m["delta"] = mustMarshal(ev.Delta)
	case "response.refusal.done":
		m["refusal"] = mustMarshal(ev.Refusal)
	default:
		if ev.Part.Type == "refusal" {
			m["part"] = mustMarshal(map[string]string{"type": "refusal", "refusal": ev.Part.Refusal})
		} else {
			m["part"] = mustMarshal(map[string]any{"type": "output_text", "text": ev.Text, "annotations": []any{}})
		}
	}
}
