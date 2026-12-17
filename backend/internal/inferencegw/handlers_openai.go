package inferencegw

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	openai "github.com/openai/openai-go/v3"

	"github.com/runkora/kora/backend/internal/platform/api"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// ─── Request envelope ────────────────────────────────────────────────────────

// chatCompletionEnvelope wraps openai.ChatCompletionNewParams to additionally
// capture the stream boolean. ChatCompletionNewParams is an outbound SDK type
// that has no Stream field (streaming is selected by calling NewStreaming on
// the client, not by setting a param). We extract "stream" from the same raw
// bytes via a custom UnmarshalJSON, mirroring the messagesEnvelope pattern.
type chatCompletionEnvelope struct {
	Params openai.ChatCompletionNewParams
	Stream bool
	size   int
}

func (e *chatCompletionEnvelope) UnmarshalJSON(b []byte) error {
	e.size = len(b)
	if err := e.Params.UnmarshalJSON(b); err != nil {
		return err
	}
	var raw struct {
		Stream bool `json:"stream"`
	}
	_ = json.Unmarshal(b, &raw)
	e.Stream = raw.Stream
	return nil
}

// ─── POST /chat/completions ───────────────────────────────────────────────────

func (c *Controller) handleChatCompletions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	// 100 MB: accommodates large conversation histories with extended thinking
	// blocks. Each thinking block can be 10s of KB; long sessions can easily
	// exceed the previous 10 MB limit.
	r.Body = http.MaxBytesReader(w, r.Body, 100<<20)

	// Decode directly into the openai-go SDK wire type — zero translation loss.
	// Tool definitions, response_format, logprobs, seed, and all other fields
	// pass through to the provider unchanged.
	var env chatCompletionEnvelope
	if err := api.DecodeBody(r, &env); err != nil {
		api.ErrorResponse(ctx, w, c.logger, api.ClassifyDecodeError(err), err)
		return
	}
	params := env.Params
	ctx = withRequestBound(ctx, env.size, max(params.MaxTokens.Value, params.MaxCompletionTokens.Value), params.N.Value)
	r = r.WithContext(ctx)

	if env.Stream {
		c.handleChatCompletionsStream(w, r, params)
		return
	}

	resp, err := c.svc.ChatCompletion(ctx, params)
	publishLosses(ctx, w)
	if err != nil {
		api.ErrorResponse(ctx, w, c.logger, inferenceErrorResponse(err), err)
		return
	}

	if raw := resp.RawJSON(); raw != "" {
		api.JSON(ctx, w, c.logger, http.StatusOK, json.RawMessage(raw))
		return
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, translatedChat(resp))
}

// handleChatCompletionsStream writes a Server-Sent Events stream.
// Each chunk is emitted as "data: <json>\n\n"; the stream is terminated
// with "data: [DONE]\n\n" on success.
// On mid-stream provider error a final error chunk is emitted before close.
func (c *Controller) handleChatCompletionsStream(
	w http.ResponseWriter,
	r *http.Request,
	params openai.ChatCompletionNewParams,
) {
	ctx := r.Context()

	chunks, err := c.svc.ChatCompletionStream(ctx, params)
	publishLosses(ctx, w)
	if err != nil {
		api.ErrorResponse(ctx, w, c.logger, inferenceErrorResponse(err), err)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	flusher, canFlush := w.(http.Flusher)

	writeSSE := func(payload any) error {
		data, jsonErr := json.Marshal(payload)
		if jsonErr != nil {
			return fmt.Errorf("marshal sse frame: %w", jsonErr)
		}
		if _, writeErr := fmt.Fprintf(w, "data: %s\n\n", data); writeErr != nil {
			return fmt.Errorf("write sse frame: %w", writeErr)
		}
		if canFlush {
			flusher.Flush()
		}
		return nil
	}

	for result := range chunks {
		if result.Err != nil {
			c.logger.Error(ctx, "chat completion stream error",
				logging.Field{Key: "error", Value: result.Err.Error()},
			)
			apiErr := inferenceErrorResponse(result.Err)
			_ = writeSSE(map[string]any{
				"error": map[string]string{
					"type":    apiErr.Code,
					"message": apiErr.Message,
				},
			})
			return
		}
		if result.Chunk != nil {
			raw, marshalErr := marshalStreamChunk(result.Chunk)
			if marshalErr != nil {
				c.logger.Error(ctx, "sse marshal error",
					logging.Field{Key: "error", Value: marshalErr.Error()},
				)
				return
			}
			if err := writeSSE(json.RawMessage(raw)); err != nil {
				c.logger.Error(ctx, "sse write error",
					logging.Field{Key: "error", Value: err.Error()},
				)
				return
			}
		}
	}

	if _, err := fmt.Fprint(w, "data: [DONE]\n\n"); err != nil {
		c.logger.Error(ctx, "sse done write error",
			logging.Field{Key: "error", Value: err.Error()},
		)
	}
	if canFlush {
		flusher.Flush()
	}
}

// ─── GET /models ──────────────────────────────────────────────────────────────

// modelObjectPricing carries effective pricing for display.
// Token fields reflect the lowest-cost enabled route. Non-token fields carry
// the raw per-unit costs for models where token pricing is absent or
// supplemented by another billing dimension.
// Token fields use *float64 so explicit zero (free-tier) is preserved in JSON;
// omitempty on a *float64 pointer omits only nil, not zero.
// Non-token fields use float64+omitempty — they are genuinely absent when zero.
// NonTokenOnly is true when the VM has no token-priced routes and the pricing
// was sourced from non-token dimensions only.
type modelObjectPricing struct {
	EffectiveInputCostPer1M  *float64 `json:"effective_input_cost_per_1m,omitempty"`
	EffectiveOutputCostPer1M *float64 `json:"effective_output_cost_per_1m,omitempty"`
	CacheReadCostPer1M       float64  `json:"cache_read_cost_per_1m,omitempty"`
	CacheWriteCostPer1M      float64  `json:"cache_write_cost_per_1m,omitempty"`
	ImageInputCost           float64  `json:"image_input_cost,omitempty"`
	ImageOutputCost          float64  `json:"image_output_cost,omitempty"`
	RequestInputCost         float64  `json:"request_input_cost,omitempty"`
	RequestOutputCost        float64  `json:"request_output_cost,omitempty"`
	SecondInputCost          float64  `json:"second_input_cost,omitempty"`
	SecondOutputCost         float64  `json:"second_output_cost,omitempty"`
	AudioInputCostPer1M      float64  `json:"audio_input_cost_per_1m,omitempty"`
	AudioOutputCostPer1M     float64  `json:"audio_output_cost_per_1m,omitempty"`
	NonTokenOnly             bool     `json:"non_token_only,omitempty"`
}

// modelObject is the unified /v1/models response shape supporting both OpenAI and Anthropic clients.
// Fields are tagged so that:
//   - OpenAI clients read: id, object, created, owned_by, family, display_name, status, and extended fields
//   - Anthropic clients read: id, type, created_at, display_name, has_more, first_id, last_id
//
// The response is unconditional rather than gated on the "anthropic-version" header: several
// agent harnesses (e.g. Claude Code via ANTHROPIC_BASE_URL) issue Anthropic-shaped requests
// without ever sending that header, so header presence is not a reliable dialect signal.
// Both sets of clients ignore unknown fields, so a single response satisfies both dialects
// without needing to detect which one is asking.
type modelObject struct {
	TokenLimits
	ID               string              `json:"id"`
	Object           string              `json:"object"`     // always "model" (OpenAI format)
	Type             string              `json:"type"`       // always "model" (Anthropic format)
	Created          int64               `json:"created"`    // Unix timestamp (OpenAI format)
	CreatedAt        string              `json:"created_at"` // RFC3339 UTC (Anthropic format)
	OwnedBy          string              `json:"owned_by"`
	Family           string              `json:"family,omitempty"`
	DisplayName      string              `json:"display_name,omitempty"`
	Status           string              `json:"status"`
	Aliases          []string            `json:"aliases,omitempty"`
	InputModalities  []Modality          `json:"input_modalities,omitempty"`
	OutputModalities []Modality          `json:"output_modalities,omitempty"`
	Dialects         []APIDialect        `json:"dialects,omitempty"`
	Capabilities     []ModelCapability   `json:"capabilities,omitempty"`
	Pricing          *modelObjectPricing `json:"pricing,omitempty"`
}

// modelsResponse is the unified /v1/models response shape supporting both OpenAI and Anthropic clients.
// OpenAI clients use: object, data. Anthropic clients use: data, has_more, first_id, last_id.
// See modelObject for why this is unconditional rather than header-gated.
type modelsResponse struct {
	Object  string        `json:"object"` // always "list" (OpenAI format)
	Data    []modelObject `json:"data"`
	HasMore bool          `json:"has_more"` // false for now (Anthropic format)
	FirstID *string       `json:"first_id"` // ID of first model (Anthropic format)
	LastID  *string       `json:"last_id"`  // ID of last model (Anthropic format)
}

// pmKey is the composite key used to look up provider models by (provider, modelID).
type pmKey struct {
	provider ProviderName
	modelID  string
}

// buildProviderModelIndex constructs a lookup map from (provider, modelID) to
// ProviderModel. Aliases are also indexed so routes stored with a shorter or
// alternative ID (e.g. without a region prefix) still resolve.
func buildProviderModelIndex(providerModels []ProviderModel) map[pmKey]*ProviderModel {
	idx := make(map[pmKey]*ProviderModel, len(providerModels))
	for i := range providerModels {
		pm := &providerModels[i]
		idx[pmKey{pm.Provider, pm.ModelID}] = pm
		for _, alias := range pm.Aliases {
			if _, exists := idx[pmKey{pm.Provider, alias}]; !exists {
				idx[pmKey{pm.Provider, alias}] = pm
			}
		}
	}
	return idx
}

// vmAvailabilityStatus returns "available" if the virtual model is enabled and
// has at least one effectively routable target — i.e. a route that is enabled,
// not disabled by a provider override, and backed by a configured connector.
func vmAvailabilityStatus(vm VirtualModel, snap *virtualCatalogSnapshot, connectors map[ProviderName]ProviderConnector) string {
	if !vm.Enabled {
		return "unavailable"
	}
	for _, r := range vm.Routes {
		if !r.Enabled {
			continue
		}
		if snap != nil && snap.disabledRoutes[string(r.Provider)+"/"+r.ModelID] {
			continue
		}
		if _, ok := connectors[r.Provider]; !ok {
			continue
		}
		return "available"
	}
	return "unavailable"
}

// aggregateVMMetadata unions the modalities, dialects, and capabilities from
// all enabled routes of vm, using the provider model index for enrichment.
// Returns empty slices when the model is unavailable or no provider data exists.
func aggregateVMMetadata(vm VirtualModel, idx map[pmKey]*ProviderModel, disabled map[string]bool, connectors map[ProviderName]ProviderConnector) (
	inputMods []Modality, outputMods []Modality, dialects []APIDialect, caps []ModelCapability,
) {
	inputSet := map[Modality]bool{}
	outputSet := map[Modality]bool{}
	dialectSet := map[APIDialect]bool{}
	capSet := map[ModelCapability]bool{}

	for _, route := range vm.Routes {
		if !catalogRouteEnabled(route, disabled, connectors) {
			continue
		}
		pm, ok := idx[pmKey{route.Provider, route.ModelID}]
		if !ok {
			continue
		}
		for _, m := range pm.InputModalities {
			inputSet[m] = true
		}
		for _, m := range pm.OutputModalities {
			outputSet[m] = true
		}
		for _, d := range pm.Dialects {
			dialectSet[d] = true
		}
		for _, c := range pm.Capabilities {
			capSet[c] = true
		}
	}

	for m := range inputSet {
		inputMods = append(inputMods, m)
	}
	for m := range outputSet {
		outputMods = append(outputMods, m)
	}
	for d := range dialectSet {
		dialects = append(dialects, d)
	}
	for c := range capSet {
		caps = append(caps, c)
	}
	slices.Sort(inputMods)
	slices.Sort(outputMods)
	slices.Sort(dialects)
	slices.Sort(caps)
	return
}

// parseCapabilityFilter flattens the raw values of a repeatable, comma-separated
// capability query parameter into a validated list. Whitespace is trimmed and
// empty entries are ignored. Any value outside KnownCapabilities yields an
// error wrapping ErrUnknownCapability that names the value and lists the valid
// ones. A nil result means no filter.
func parseCapabilityFilter(raw []string) ([]ModelCapability, error) {
	var out []ModelCapability
	for _, group := range raw {
		for part := range strings.SplitSeq(group, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			capability := ModelCapability(part)
			if !slices.Contains(knownCapabilities, capability) {
				valid := make([]string, len(knownCapabilities))
				for i, k := range knownCapabilities {
					valid[i] = string(k)
				}
				return nil, fmt.Errorf("%w %q: valid values are %s",
					ErrUnknownCapability, part, strings.Join(valid, ", "))
			}
			out = append(out, capability)
		}
	}
	return out, nil
}

// matchesCapabilityFilter reports whether caps includes any of want. An empty
// want matches everything; a model with no capabilities matches no non-empty filter.
func matchesCapabilityFilter(caps, want []ModelCapability) bool {
	if len(want) == 0 {
		return true
	}
	return slices.ContainsFunc(want, func(w ModelCapability) bool {
		return slices.Contains(caps, w)
	})
}

// lacksTokenPricing reports whether a ModelPricing has no token-priced
// dimensions. Routes where both token fields are zero are excluded from the
// vmEffectivePricing comparator — effective price is defined in token units.
func lacksTokenPricing(p ModelPricing) bool {
	return p.InputCostPerMillion == 0 && p.OutputCostPerMillion == 0
}

// hasNonTokenPricing reports whether a ModelPricing has any non-zero
// non-token cost dimension.
func hasNonTokenPricing(p ModelPricing) bool {
	return p.ImageInputCost > 0 || p.ImageOutputCost > 0 ||
		p.RequestInputCost > 0 || p.RequestOutputCost > 0 ||
		p.SecondInputCost > 0 || p.SecondOutputCost > 0 ||
		p.AudioInputCostPer1M > 0 || p.AudioOutputCostPer1M > 0
}

// pricingFromModelPricing builds a modelObjectPricing from a resolved
// ModelPricing. The caller is responsible for nil-gating: this function always
// returns a non-nil value. Only call it when the cache lookup succeeded — i.e.
// when the bool return of PricingCache.Price() (or a map lookup) was true.
func pricingFromModelPricing(p ModelPricing) *modelObjectPricing {
	inp := p.InputCostPerMillion
	out := p.OutputCostPerMillion
	return &modelObjectPricing{
		EffectiveInputCostPer1M:  &inp,
		EffectiveOutputCostPer1M: &out,
		CacheReadCostPer1M:       p.CacheReadCostPerMillion,
		CacheWriteCostPer1M:      p.CacheWriteCostPerMillion,
		ImageInputCost:           p.ImageInputCost,
		ImageOutputCost:          p.ImageOutputCost,
		RequestInputCost:         p.RequestInputCost,
		RequestOutputCost:        p.RequestOutputCost,
		SecondInputCost:          p.SecondInputCost,
		SecondOutputCost:         p.SecondOutputCost,
		AudioInputCostPer1M:      p.AudioInputCostPer1M,
		AudioOutputCostPer1M:     p.AudioOutputCostPer1M,
	}
}

// vmEffectivePricing returns the effective pricing for a virtual model.
// First pass: finds the enabled route with the lowest combined token cost.
// A route is available when it passes all three gates:
//  1. route.Enabled (admin toggle)
//  2. not in disabledRoutes (no provider_model_overrides row)
//  3. the provider connector is configured in this deployment
//
// If no token-priced route exists, second pass: picks the first enabled route
// with any non-token cost data and returns it with NonTokenOnly: true.
// Returns nil when no enabled route has any pricing data at all.
//
// priceOf is the PricingCache lookup billing uses, so the list shows the price a
// request on the same route is charged.
func vmEffectivePricing(vm VirtualModel, priceOf func(ProviderName, string) (ModelPricing, bool), disabledRoutes map[string]bool, connectors map[ProviderName]ProviderConnector) *modelObjectPricing {
	routePricing := func(route VirtualModelRoute) (ModelPricing, bool) {
		if !route.Enabled {
			return ModelPricing{}, false
		}
		if disabledRoutes[string(route.Provider)+"/"+route.ModelID] {
			return ModelPricing{}, false
		}
		if _, ok := connectors[route.Provider]; !ok {
			return ModelPricing{}, false
		}
		return priceOf(route.Provider, route.ModelID)
	}

	var best *ModelPricing
	for _, route := range vm.Routes {
		p, ok := routePricing(route)
		if !ok || lacksTokenPricing(p) {
			continue
		}
		if best == nil || (p.InputCostPerMillion+p.OutputCostPerMillion) < (best.InputCostPerMillion+best.OutputCostPerMillion) {
			copy := p
			best = &copy
		}
	}
	if best != nil {
		return pricingFromModelPricing(*best)
	}

	// No token-priced route — fall back to non-token data if available.
	for _, route := range vm.Routes {
		p, ok := routePricing(route)
		if !ok || !hasNonTokenPricing(p) {
			continue
		}
		out := pricingFromModelPricing(p)
		out.NonTokenOnly = true
		out.EffectiveInputCostPer1M = nil
		out.EffectiveOutputCostPer1M = nil
		return out
	}
	return nil
}

// handleListModels returns all virtual models in the catalog, enriched with
// provider metadata. Status reflects whether the model is enabled and has at
// least one active route — disabled models or those with no enabled routes are
// returned as "unavailable" without enrichment.
//
// The optional capability query parameter (repeatable and/or comma-separated)
// keeps only models whose aggregated capabilities include any requested value.
func (c *Controller) handleListModels(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	wantCaps, err := parseCapabilityFilter(r.URL.Query()["capability"])
	if err != nil {
		api.ErrorResponse(ctx, w, c.logger, api.BadRequestError("invalid_request", err.Error(), nil), err)
		return
	}

	vms, err := c.svc.ListModels(ctx)
	if err != nil {
		api.ErrorResponse(ctx, w, c.logger, inferenceErrorResponse(err), err)
		return
	}

	// Build provider model index, triggering discovery if the cache is empty.
	providerModels := c.svc.ProviderModels()
	if len(providerModels) == 0 {
		if discovered, err := c.svc.DiscoverProviderModels(ctx); err == nil {
			providerModels = discovered
		}
	}
	pmIdx := buildProviderModelIndex(providerModels)

	snap := c.svc.router.virtualCatalog.Load()

	var disabledRoutes map[string]bool
	if snap != nil {
		disabledRoutes = snap.disabledRoutes
	}

	connectors := c.svc.router.connectorMap()
	now := time.Now().Unix()
	data := make([]modelObject, 0, len(vms))
	for _, vm := range vms {
		status := vmAvailabilityStatus(vm, snap, connectors)

		var inputMods []Modality
		var outputMods []Modality
		var dialects []APIDialect
		var caps []ModelCapability
		var limits TokenLimits
		if status == "available" {
			inputMods, outputMods, dialects, caps = aggregateVMMetadata(vm, pmIdx, disabledRoutes, connectors)
			limits = c.svc.router.metadata.commonLimits(vm, pmIdx, disabledRoutes, connectors)
		}
		if !matchesCapabilityFilter(caps, wantCaps) {
			continue
		}

		data = append(data, modelObject{TokenLimits: limits,
			ID:               vm.FullID(),
			Object:           "model",
			Type:             "model",
			Created:          now,
			CreatedAt:        time.Unix(now, 0).UTC().Format(time.RFC3339),
			OwnedBy:          vm.Family,
			Family:           vm.Family,
			DisplayName:      vm.DisplayName,
			Status:           status,
			InputModalities:  inputMods,
			OutputModalities: outputMods,
			Dialects:         dialects,
			Capabilities:     caps,
			Pricing:          vmEffectivePricing(vm, c.svc.pricing.Price, disabledRoutes, connectors),
		})
	}

	resp := modelsResponse{
		Object:  "list",
		Data:    data,
		HasMore: false,
	}
	if len(data) > 0 {
		firstID := data[0].ID
		lastID := data[len(data)-1].ID
		resp.FirstID = &firstID
		resp.LastID = &lastID
	}
	api.JSON(ctx, w, c.logger, http.StatusOK, resp)
}

// ─── SSE serialization ────────────────────────────────────────────────────────
//
// The openai-go response types have no omitempty on their struct fields, so
// encoding/json emits every zero value (e.g. "role":"", "tool_calls":null).
// Strict client validators — notably the Zod schemas in the openai npm package
// used by OpenCode and Codex CLI — reject those values. The private types below
// carry omitempty on all optional fields; marshalStreamChunk uses them to
// produce clean outbound SSE frames regardless of which provider emitted the
// chunk.

type sseChunk struct {
	ID      string      `json:"id"`
	Object  string      `json:"object"`
	Created int64       `json:"created"`
	Model   string      `json:"model"`
	Choices []sseChoice `json:"choices"`
	Usage   *sseUsage   `json:"usage,omitempty"`
}

type sseChoice struct {
	Index        int64    `json:"index"`
	Delta        sseDelta `json:"delta"`
	FinishReason string   `json:"finish_reason,omitempty"`
}

type sseDelta struct {
	Refusal   string        `json:"refusal,omitempty"`
	Role      string        `json:"role,omitempty"`
	Content   string        `json:"content,omitempty"`
	ToolCalls []sseToolCall `json:"tool_calls,omitempty"`
}

type sseToolCall struct {
	Index int64  `json:"index"`
	ID    string `json:"id,omitempty"`
	Type  string `json:"type,omitempty"`
	// Function is intentionally not omitempty. The OpenAI streaming protocol
	// requires the "function" key to be present on every tool_call delta,
	// including input_json_delta chunks where only Arguments is populated and
	// Name is an empty string. Strict client validators (e.g. the openai npm
	// package's Zod schemas) reject tool_call deltas that are missing the key.
	Function sseToolCallFunction `json:"function"`
}

type sseToolCallFunction struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`
}

type sseUsage struct {
	CompletionTokensDetails *sseCompletionTokensDetails `json:"completion_tokens_details,omitempty"`
	PromptTokens            int64                       `json:"prompt_tokens,omitempty"`
	CompletionTokens        int64                       `json:"completion_tokens,omitempty"`
	TotalTokens             int64                       `json:"total_tokens,omitempty"`
	PromptTokensDetails     *ssePromptTokensDetails     `json:"prompt_tokens_details,omitempty"`
}

type sseCompletionTokensDetails struct {
	ReasoningTokens int64 `json:"reasoning_tokens"`
}

// ssePromptTokensDetails names the cached subset of prompt_tokens. Clients that
// meter spend read it to tell a cache hit from a full-price prompt.
type ssePromptTokensDetails struct {
	CachedTokens int64 `json:"cached_tokens"`
}

func marshalStreamChunk(c *openai.ChatCompletionChunk) ([]byte, error) {
	if raw := c.RawJSON(); raw != "" {
		return []byte(raw), nil
	}
	obj := string(c.Object)
	if obj == "" {
		obj = "chat.completion.chunk"
	}
	created := c.Created
	if created == 0 {
		created = time.Now().Unix()
	}
	out := sseChunk{
		ID:      c.ID,
		Object:  obj,
		Created: created,
		Model:   c.Model,
		Choices: []sseChoice{},
	}

	for _, ch := range c.Choices {
		choice := sseChoice{
			Index:        ch.Index,
			FinishReason: ch.FinishReason,
			Delta: sseDelta{
				Role:    ch.Delta.Role,
				Content: ch.Delta.Content,
				Refusal: ch.Delta.Refusal,
			},
		}
		for _, tc := range ch.Delta.ToolCalls {
			choice.Delta.ToolCalls = append(choice.Delta.ToolCalls, sseToolCall{
				Index: tc.Index,
				ID:    tc.ID,
				Type:  tc.Type,
				Function: sseToolCallFunction{
					Name:      tc.Function.Name,
					Arguments: tc.Function.Arguments,
				},
			})
		}
		out.Choices = append(out.Choices, choice)
	}

	u := c.Usage
	if u.PromptTokens != 0 || u.CompletionTokens != 0 {
		out.Usage = &sseUsage{
			PromptTokens:     u.PromptTokens,
			CompletionTokens: u.CompletionTokens,
			TotalTokens:      u.TotalTokens,
		}
		if n := u.CompletionTokensDetails.ReasoningTokens; n != 0 {
			out.Usage.CompletionTokensDetails = &sseCompletionTokensDetails{ReasoningTokens: n}
		}
		if cached := u.PromptTokensDetails.CachedTokens; cached != 0 {
			out.Usage.PromptTokensDetails = &ssePromptTokensDetails{CachedTokens: cached}
		}
	}

	return json.Marshal(out)
}

// The SDK's output unions include empty legacy function_call and audio objects
// when re-encoded. Clients replaying such a message get a spurious second call.
// Native responses retain their original wire JSON.
func translatedChat(c *openai.ChatCompletion) any {
	type call struct {
		ID       string                                               `json:"id"`
		Type     string                                               `json:"type"`
		Function openai.ChatCompletionMessageFunctionToolCallFunction `json:"function"`
	}
	type message struct {
		Role      string `json:"role"`
		Content   string `json:"content"`
		Refusal   string `json:"refusal,omitempty"`
		ToolCalls []call `json:"tool_calls,omitempty"`
	}
	type choice struct {
		Index        int64   `json:"index"`
		Message      message `json:"message"`
		FinishReason string  `json:"finish_reason"`
	}
	choices := make([]choice, 0, len(c.Choices))
	for _, ch := range c.Choices {
		m := message{Role: "assistant", Content: ch.Message.Content, Refusal: ch.Message.Refusal}
		for _, tc := range ch.Message.ToolCalls {
			m.ToolCalls = append(m.ToolCalls, call{ID: tc.ID, Type: tc.Type, Function: tc.Function})
		}
		choices = append(choices, choice{Index: ch.Index, Message: m, FinishReason: ch.FinishReason})
	}
	return map[string]any{"id": c.ID, "object": "chat.completion", "created": c.Created, "model": c.Model, "choices": choices, "usage": c.Usage}
}
