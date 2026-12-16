# Inference protocol compatibility

**Status** Accepted  
**Date** 2026-12-16  
**PRD** [Inference protocol compatibility](../prd/inference-protocol-compatibility.md)

## Context

[The Responses ADR](2026-05-03-embeddings-and-responses-api-endpoints.md) chose native dispatch with targeted bridges. This amends its provider matrix. A Messages client cannot reach Chat deployments and neither Messages nor Chat can reach Responses-only deployments. Protocol availability depends on the actual deployment, including the Bedrock backend selected after discovery.

## Decision Drivers

Harnesses depend on ordered tool calls, incremental events and accurate metering. A provider may support only one of the three protocols for a given deployment.

## Considered Options

1. Implement three more independent pairs. This duplicates tool, content and usage handling.
2. Replace every converter with [llm-translate v0.4.0](https://pkg.go.dev/github.com/xibodev/llm-translate@v0.4.0). This MIT Go module has no external dependencies. Source review found that ChatToResponses invents empty results for unmatched calls, ResponsesToChat drops text alongside function calls and ResponsesToChatChunks requires a complete response. A wholesale swap would regress streaming and existing namespace handling.
3. Use the module for the new request translations behind validation, retaining SDK transport and local stream handling. Reuse the same Chat path for Messages to Responses without a second network hop.
4. Own six typed conversions using the provider SDKs. Share validation and tool handling. Translate Messages directly to Responses to preserve interleaved blocks and avoid serialising conversation history twice.

## Decision

Choose option 4. Map requests between typed provider SDK values. Use JSON for individual union variants and wire events that need their original shape.

### Rationale

The gateway must preserve tool ordering and account for known losses. Converting the whole history through an intermediate JSON representation on each turn would add parsing and allocation work. Keep native routes first and existing forward bridges. Use the connector's existing Chat methods for Messages requests to Chat deployments, and its Responses methods for Messages and Chat requests to Responses-only deployments. This is an acyclic path and each request still has a single provider dispatch per attempt. On Vertex use Messages for Claude and Chat Completions for other text models. Do not infer capabilities of arbitrary Azure deployment aliases from their spelling alone.

This changes **how it connects**. Caller identity and delegation stay in the service. Access checks, budgets, retry selection and usage recording remain outside conversion. Provider clients retain credentials. No request is sent to a translation service. No conversion may fabricate a tool result. Return translation errors for unsupported required controls on new routes. Prefer dropping cache placement hints to dropping user content.

## Consequences

Text must arrive incrementally. Tool arguments may be held until a complete call is available so parallel calls can be emitted as ordered Messages blocks. Unavailable upstream usage cannot be reconstructed. Map cached tokens to disjoint buckets for Messages. Keep provider-specific thinking signatures local to their protocol. The new bridges do not host tools or retain conversations.

Verify with fixture streams, usage and tool round trips, then exercise configured models through cluster ingress. Revert the connector routing and dialect advertisements together if a model regresses. Maintain compatibility fixtures alongside SDK updates and measure allocations separately from network latency.

## Amendment after local provider checks

In eu-west-1 the same GPT and Grok profiles returned 404 on Mantle and completed on Bedrock Runtime. Preserve the full profile ID on Runtime. Keep bare Mantle models on Mantle. Its model list includes Chat-only deployments, so route their Responses requests through the connector's Chat implementation. Preserve native GPT-OSS Responses.

Bedrock rejected Nova and older Mistral requests on its OpenAI transport but accepted them through Converse. Use the existing AWS runtime client with ConverseStream for those families and accumulate the same events for synchronous clients. Keep this provider-specific adaptation inside Bedrock. Do not automatically change regional settings, data retention or account access to make another model available.

For global profiles use Runtime, preserving the full ID. Existing US-prefixed and bare GPT deployments keep their Mantle mapping. Use the SDK's Mantle Messages service for discovered Anthropic Mantle IDs. This service uses the configured connector's refreshable SigV4 credentials. Nova Micro, Lite and Pro v1 accept at most 10,000 output tokens. Bound larger requests to this limit and preserve smaller caller limits.

## Validation

The [local cluster audit](../architecture/inference-gateway-audit-2026-12-16.md) records coverage, losses and unresolved provider behavior. The three request APIs are Messages, Chat Completions and Responses. No legacy text completions endpoint is implied.
