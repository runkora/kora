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

The [initial audit](../architecture/inference-gateway-audit-2026-12-16.md) and [stack audit](../architecture/inference-gateway-audit-2026-12-17.md) record coverage, losses and unresolved provider behavior. The three request APIs are Messages, Chat Completions and Responses. No legacy text completions endpoint is implied.

## Deployment metadata decision

### Context and options

Model IDs can be tenant-defined deployment names. Pricing lookups strip versions and sometimes fall back across clouds. Reusing those lookups for capabilities risks assigning a different deployment's limits. Probing a context ceiling by submitting long prompts incurs charges, can be affected by truncation and cannot establish a precise ceiling. A successful call is evidence of availability only.

### Decision

Keep capability evidence alongside discovery. Read explicit limits from provider listings. Allow exact provider and model settings for private deployments. Use reviewed provider specifications for fixed versioned models. Reuse the background pricing download for advisory LiteLLM fields, keyed by exact model and transport. Keep a separate dated snapshot of models.dev context estimates. Review numeric changes in version control. Only expose community data on the provider catalog. Do not contact another service on an inference request, infer a combined window from an input cap, add token caps together or guess a deployment's base model. Track source per field. Omit unknowns and keep unverified estimates separate from guaranteed limits. A disabled route must have no influence on an advertised limit. The virtual model exposes the common minimum across all eligible targets.

The metadata changes **how it connects**. Metadata grants no access, creates no routes and receives no credentials or prompts. The requesting identity, delegation, OPA checks and enabled route set remain authoritative.

### Consequences

Provider-specific fields may be sparse. An empty or failed refresh must not erase the last successful in-process catalog. Community estimates expire and cannot increase a provider limit or cause a request to be rejected. Model aliases and Azure deployments need explicit settings when their identity cannot be established.

## Reliability and verification across the stack

Use the gateway's existing retry controller. A local conversion limitation may skip to another configured route before network dispatch. An invalid message, an explicit upstream request rejection or a caller cancellation terminates the attempt sequence. Prefer a cancellation-aware bounded wait with jitter over a fixed sleep. Bound time to first upstream event and inactivity separately from downstream keepalives. After the first upstream event the selected stream owns the turn. Never restart a partially delivered turn. A buffered call that reads an upstream stream internally uses the same two deadlines. Any other buffered call has one configurable overall deadline, five minutes by default. A buffered timeout fails over to the next target without retrying the same one.

Verify translations with offline protocol fixtures. Track only event types, outcomes, timings and feature names in diagnostics. Account for all attempts under the original principal. Further work on persistent health decisions and automatic model substitution requires its own storage and failure-mode decision.

## Translation fidelity and operational rollout

### Context and options

A fixed permissive translator hides feature loss. Rejecting every hint breaks mixed harness configurations. A global route health store would require extra coordination on every attempt. Synthetic probes on customer traffic could leak content.

### Decision

Accept X-Kora-Translation on inference requests. Compatible preserves harness defaults and reports known optional losses in X-Kora-Translation-Loss. Strict refuses any reported loss. Best-effort additionally allows dropping unknown optional tool variants. Reject a required choice when its tool cannot be represented. Collect only fixed feature labels during synchronous conversion. Clear route-specific evidence on each new attempt.

Use a process-local, bounded circuit per tenant, configured target and capability for repeated transient provider errors. Permit one recovery attempt after cooldown. Ignore local translation failures, caller cancellation and policy denials. Reuse existing OTel metrics and synthetic fixtures. Keep credentials local. This changes how an agent connects. Identity, grants, permitted targets and credential injection remain unchanged.

### Consequences

Health is local to a replica and resets on restart. A four-minute gap between transient failures resets the consecutive failure count before the circuit opens. A stream cannot retry once started. Fidelity reports describe known transformations and cannot detect future SDK field loss. Roll back by reverting the associated change.

## Tenant spend limits

### Context and options

The grant, role, tenant, run and delegation budgets compare recorded spend with their limits through policy before dispatch. Concurrent requests can pass the same check. A reservation before each attempt would bound that overshoot. It needs a size for every request, a release on every exit path and storage that outlives the request. OpenAI and Anthropic enforce spend limits on recorded spend without reservations.

### Decision

Check budgets against recorded spend before dispatch and refuse a request once spend reaches a limit. Hold no reservation and accept overshoot by requests already in flight, the model OpenAI and Anthropic use. Charge a stream that ends early, by client disconnect or upstream error, from the usage the gateway observed. Refuse a tenant with a spending ceiling when its recorded spend cannot be read. This affects what can be accessed through the existing spending constraint, with identity, policy decisions and credentials unchanged.

### Consequences

A tenant can exceed its limit by the cost of its requests in flight when the limit is reached. A stream that stops before its provider reports usage records only the tokens observed. Other budget storage and policy failures still fail open. No migration or configuration is added.

## Reasoning on translated routes

### Context and options

Kimi K3.1 on Bedrock returns `reasoning_content` on Chat Completions messages and stream deltas. The Chat bridges dropped it and still metered its tokens. Chat Completions defines no reasoning input. Bedrock accepted `reasoning_content` on a Kimi assistant message in a local check. Other Chat providers can reject an unknown message field. With thinking enabled or disabled, Bedrock Claude rejects a thinking block that has an empty signature.

### Decision

Map Chat reasoning to the client's native form. A Messages client receives `thinking` blocks with an empty signature, in the order the target produced them. A Responses client receives `reasoning` items with `reasoning_text` content, an `rs_chat_` id and no summary or encrypted content. These blocks and items are the gateway's own output. Drop them from history sent to a Chat target without a loss label. The Messages handler removes thinking blocks with an empty signature before routing. Every other part of the native Messages path stays unchanged. Signed or redacted thinking blocks keep their `thinking_history` label, and every other reasoning item keeps its `reasoning_history` label.

### Consequences

Clients receive the reasoning they are metered for. A conversation can continue on Claude after a Chat target, through a virtual model fallback or a `/model` switch. Strict translation accepts a later turn that carries synthesised reasoning back to a Chat target.
