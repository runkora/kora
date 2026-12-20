# Inference protocol compatibility

**Status** Approved  
**Created** 2026-12-16  
**Last Updated** 2026-12-16  
**Owner** Inference gateway  
**Stakeholders** Harness maintainers and tenant administrators

## Executive Summary

A developer should be able to select an authorised text model in Claude Code, Codex or OpenCode without changing harness protocols. Prefer a native endpoint. Translate only when the upstream lacks the requested API.

## Problem Statement

Before this change, the compatible connector supported the following combinations in both response modes. Rows are incoming requests and columns are the only upstream API available.

| Client | Messages | Chat Completions | Responses |
| --- | --- | --- | --- |
| Messages | native | missing | missing |
| Chat Completions | translated | native | missing |
| Responses | translated | translated | native |

A listed model can therefore fail before inference. A successful HTTP status can also hide lost tool arguments, incomplete output or missing usage.

## Goals and Objectives

Support the three native paths and six translations in both response modes. Preserve the caller, tool history and usage through each conversion.

## User Stories

- As a harness user I can send text, instructions, model controls, images where supported and a complete function call and result turn on each supported pair.
- As an operator I can distinguish unsupported features, provider failures and interrupted streams. Preserve usage and cache accounting across translations.
- As a tenant administrator I expect the same caller, policy, budget, provider credentials and audit trail on every path.

## Requirements and Acceptance Criteria

1. Exercise all nine combinations with and without streaming against deterministic upstream fixtures. Keep native requests on native paths. Advertise only working dialects. Cover model-specific routes on managed providers separately.
2. Preserve argument precision, call IDs, order, stop reasons and limits. Reject unrepresentable required features before dispatch. Document optional losses such as provider cache hints. Never silently discard a tool or convert an interrupted stream to success.
3. Deliver incremental events with valid block lifecycles and final usage. Test parallel calls, cancellation, malformed input and upstream failures.
4. Smoke test each authorised chat model on each advertised API with bounded synthetic prompts. Record exclusions separately from failures. Verify a tool round trip before claiming harness compatibility.
5. Own all six directional conversions in Go. Measure time and allocations for tool history and replies against the previous library implementation. Support structured output, function strictness and parallel-call controls where the destination supports them.

## Non-Goals and Rollout

No legacy text completions endpoint, emulation of hosted tools or cross-provider conversation storage. Embeddings and decisions keep their own routes. Start with compatible endpoints and enable managed routes only after checking their model dispatch. Roll back by withdrawing the new dialect and routing together.

## Deployment metadata and reliability

A harness needs the limits of the deployment it can actually reach. A context window, a maximum input and a maximum generation are independent claims. Keep unknown fields absent. A virtual model with fallbacks should advertise only what each eligible route can support. Admins need the evidence behind each field and a way to describe private deployments.

For the next increments, expose translation losses without recording content. Distinguish malformed input from a limitation of a particular target. Bound attempts and stalled streams, retain the original identity and model policy, and prevent replay after output. Exercise these rules with deterministic fault injection and a repeatable live harness suite.

Track time to first output, end to end latency and cancellation under concurrency. Keep metric dimensions bounded. Test long histories, parallel tools and partial failures. For spending guarantees, separately validate reservation, settlement and expiry against concurrent requests, including unknown prices and provider disconnects. The existing soft budget semantics remain in effect until that change is rolled out.

## Fidelity and operational acceptance

A caller can require rejection of known lossy conversions, accept ordinary harness defaults or explicitly allow omission of optional unknown tools. Every reported loss uses a fixed feature label. A failed route must not contaminate the final response. No mode permits losing required choices, malformed tool history or policy controls.

An operator needs a short recovery window for transient upstream failures, live probes that run without production prompts, a repeatable local load baseline and a dashboard for changes in latency, retries and outcomes. Budget enforcement needs a separate opt-in mode that bounds concurrent commitments and fails closed without a defensible upper bound. Exercise the full stack through the local cluster before promoting it.

## Concurrent spend control

A tenant administrator can enroll in an additional monthly commitment ceiling with explicit maximum charges per configured deployment. Each attempt reserves separately. A request with no defensible bound or price fails closed. Never release spend on an ambiguous disconnect. Settlement must be idempotent. Concurrent attempts must not admit more than the available balance. The next UTC month starts fresh. Existing hierarchical policy and attribution apply to enrolled and unenrolled callers.
