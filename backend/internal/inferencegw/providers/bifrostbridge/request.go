package bifrostbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	anthropic "github.com/anthropics/anthropic-sdk-go"
	anthropicbf "github.com/maximhq/bifrost/core/providers/anthropic"
	openaibf "github.com/maximhq/bifrost/core/providers/openai"
	providerUtils "github.com/maximhq/bifrost/core/providers/utils"
	"github.com/maximhq/bifrost/core/schemas"
)

const integrationAnthropic = "anthropic"

// Conversion is one request's conversion state; the caller closes it when the
// response ends.
type Conversion struct {
	// Dropped lists the non-function tools removed from the request, for the
	// caller to log.
	Dropped []string

	ctx      *schemas.BifrostContext
	opt      RequestOptions
	aliases  map[string]string
	thoughts [][]string
}

// Open converts params to a /openai/v1/responses body; failures wrap ErrConversion.
func Open(parent context.Context, params anthropic.MessageNewParams, opt RequestOptions) (*Conversion, []byte, error) {
	c := &Conversion{
		ctx:     schemas.NewBifrostContext(parent, schemas.NoDeadline),
		opt:     opt,
		aliases: map[string]string{},
	}
	c.ctx.SetValue(schemas.BifrostContextKeyIntegrationType, integrationAnthropic)
	// Bedrock keeps a stored response for 30 days unless store is false.
	c.ctx.SetValue(schemas.BifrostContextKeyDisableStore, true)

	body, err := c.requestBody(params)
	if err != nil {
		c.Close()
		return nil, nil, fmt.Errorf("%w: %w", ErrConversion, err)
	}
	return c, body, nil
}

// Close releases the bifrost context; it is idempotent.
func (c *Conversion) Close() {
	c.ctx.Cancel()
}

func (c *Conversion) requestBody(params anthropic.MessageNewParams) ([]byte, error) {
	raw, err := params.MarshalJSON()
	if err != nil {
		return nil, fmt.Errorf("marshal params: %w", err)
	}
	m, err := decodeObject(raw)
	if err != nil {
		return nil, fmt.Errorf("decode params: %w", err)
	}
	c.aliasToolNames(m)
	c.rewriteToolResults(m)
	c.collectThoughts(m)
	if raw, err = json.Marshal(m); err != nil {
		return nil, fmt.Errorf("encode params: %w", err)
	}
	oai, err := c.toResponsesRequest(raw)
	if err != nil {
		return nil, err
	}
	c.applyRules(oai)
	body, err := providerUtils.MarshalProviderRequest(oai)
	if err != nil {
		return nil, fmt.Errorf("marshal responses request: %w", err)
	}
	return body, nil
}

func (c *Conversion) toResponsesRequest(raw []byte) (*openaibf.OpenAIResponsesRequest, error) {
	var req anthropicbf.AnthropicMessageRequest
	if err := schemas.Unmarshal(raw, &req); err != nil {
		return nil, fmt.Errorf("decode bifrost request: %w", err)
	}
	hub := req.ToBifrostResponsesRequest(c.ctx)
	// Claude Code puts a per-request billing header first in system. It changes
	// on every request and breaks prefix caching, so bifrost removes it.
	hub.ExtractAnthropicBillingHeader()
	hub.Provider = schemas.Bedrock
	oai := openaibf.ToOpenAIResponsesRequest(c.ctx, hub)
	if oai == nil {
		return nil, errNoRequest
	}
	return oai, nil
}

// decodeObject decodes a JSON object and keeps numbers as written, so a large
// integer in a tool input survives the round trip.
func decodeObject(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("decode object: %w", err)
	}
	return m, nil
}
