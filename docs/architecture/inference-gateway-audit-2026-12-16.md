# Inference gateway audit, 16 December 2026

See the [stack audit](inference-gateway-audit-2026-12-17.md) for the subsequent deployment and Session Manager checks.

## Result

The local cluster exposed one virtual model, Haiku. Discovery in Bedrock eu-west-1 returned 80 enabled chat entries including aliases. We exercised all 480 combinations of those entries, three protocols and two response modes through authenticated ingress on the final local deployment. The image digest began with `sha256:a5b079593527`. Temporary virtual models used the existing development provider. The existing Haiku route served its own target.

70 entries returned text and a terminal state across all six modes. Of these 420 requests, 417 included the requested marker. Voxtral Mini 3B returned unrelated text on its three synchronous calls. Eight entries were rejected by the provider and two exceeded the test deadlines. Model catalog entries can represent different names for the same weights. These results describe the tested account, region and date.

| Affected entries | Observed result | Operator action |
| --- | --- | --- |
| Claude Fable 5, 5.1 and 5.2 | Provider rejected the default data retention mode | Check provider retention requirements with the tenant before enabling |
| GLM 5.3 and 5.4 | Provider denied access to this account | Verify account eligibility |
| Claude Sonnet 4.5 dated 20250929 | Provider reported legacy access restrictions on a direct Converse check | Select a supported profile |
| Pegasus 1.2 and 1.5 | OpenAI transport rejected both and a Converse check rejected 1.2 | Exclude these deployments from text routes pending native support |
| Nemotron Nano 12B v2 and GLM 4.6 | No usable answer within probe deadlines | Check regional availability and upstream latency before enabling |

No provider entitlement or retention settings were changed.

## Harness and tool checks

Claude Code 2.1.348, Codex CLI 0.177.3 and OpenCode 1.19.6 ran locally with isolated configuration and synthetic prompts. All three returned the marker on Haiku 5.5, GPT-5.4, Ministral 3B and Nova Micro. Claude Code with Ministral returned unrelated tool-like text on the first attempt and on one of two retries. Tools were disabled. The CLI warned that it inferred context limits for unfamiliar model names. OpenCode used its installed platform binary because the wrapper lacked postinstall setup. Codex needed a loopback relay that verified the ingress certificate and forwarded Responses traffic. The relay saw disconnects after replies. Direct Codex TLS, Session Manager, sandbox provisioning and agent delegation remain unverified.

On those four models and GPT-OSS 20B, we requested a function call, checked its arguments, supplied a synthetic result using the returned ID and verified the answer. All 15 synchronous and 15 streaming first turns passed with a synchronous follow-up. We also replayed the entire translated Chat assistant message on Haiku, GPT-5.4 and Nova Micro. All three passed. No external tool executed.

A schema-constrained request returned the expected JSON on all three APIs for Haiku, GPT-5.4 and Ministral. This tests a simple object schema. It does not prove enforcement of every JSON Schema keyword. A Chat stop sequence on a Responses-only target, a stored Responses reference on a Messages target and an unmatched Messages tool result on a Chat target each returned HTTP 400.

The final run window contained 513 successful usage records for the 70 responsive routes. All had nonzero total tokens and a known price. Median recorded latency was 637 ms for Chat, 676 ms for Messages and 656 ms for Responses. The mix includes text, harness and tool probes. These are descriptive samples, unsuitable for comparing providers or estimating capacity. We observed cancellation records for all six streaming deadline probes. This check does not reconcile provider invoices or prove that every canceled synchronous request was recorded.

## Translation and performance

The gateway owns all six translations. The provider SDKs remain responsible for the native wire types and transport. We checked the pinned Go modules with `go list -m -u` and reviewed the [OpenAI migration guide](https://developers.openai.com/api/docs/guides/migrate-to-responses), [streaming events](https://developers.openai.com/api/reference/resources/responses/streaming-events) and [Claude structured outputs](https://platform.claude.com/docs/en/build-with-claude/structured-outputs). The SDK tool discriminators matched the gateway list. The review covered structured output, strict functions, parallel calls, effort, usage and stream lifecycles.

The following medians compare the intermediate library-backed build with the final implementation. From `backend/`, run `GOMAXPROCS=2 go test -run '^$' -bench BenchmarkBridge -benchmem -benchtime=500ms -count=3 ./internal/inferencegw/providers/bridge`. The fixture contains a tool turn with system context or a mixed text and parallel-call reply. Both builds start with decoded SDK values. Network, model inference and final HTTP serialization are outside the timer.

| Conversion | Earlier µs | Final µs | Earlier allocations | Final allocations | Final bytes |
| --- | ---: | ---: | ---: | ---: | ---: |
| Messages to Chat request | 78.59 | 1.22 | 858 | 21 | 1,928 |
| Chat to Responses request | 63.96 | 1.97 | 695 | 19 | 6,176 |
| Messages to Responses request | 157.54 | 2.35 | 1,555 | 23 | 6,240 |
| Responses reply to Chat | 30.61 | 0.60 | 313 | 4 | 2,024 |

Messages streaming now retains usage counters without reconstructing the whole message for metering. The adapters can still buffer tool arguments or text for terminal snapshots. A premature stream close fails the request when the expected terminal event is missing.

## Scope and remaining risks

The audit covered the three generative endpoints, connector selection, streaming, tool history and usage. See the [decision](../adr/2026-12-16-inference-protocol-compatibility.md) for the library assessment. The compatible connector's nine client and upstream pairs have local HTTP fixtures. Bedrock was the only live provider. Azure deployment aliases, Vertex regions and external compatible endpoints still need live validation. Embeddings, decision models and image generation were outside this matrix.

Native routes preserve more features. Translated calls may omit provider cache hints, thinking controls, signed reasoning history and hosted tools. Some older bridges skip unsupported input types. The reverse adapters buffer tool arguments until the complete call is available while sending text incrementally. A client deadline remains important for a provider that stalls. The sweep used synthetic short prompts, bounded generation and client deadlines. It did not test long contexts, sustained load or a full agent run per model.

## Protocol matrix

Each pair of characters is synchronous followed by streaming. **Y** means text contained the requested marker and a terminal state was present. **T** means the model returned text without the marker. **X** means rejection or timeout. The sweep used 96 output tokens, raised to 320 for selected reasoning models. For the two slow entries we stopped the first Messages calls after more than 60 seconds and set a 35-second wall deadline for each other call. Keepalive traffic can reset a socket read timeout.

| Bedrock identifier | Messages | Chat Completions | Responses |
| --- | --- | --- | --- |
| `anthropic.claude-haiku-4-5` | YY | YY | YY |
| `eu.amazon.nova-2-lite-v1:0` | YY | YY | YY |
| `eu.amazon.nova-lite-v1:0` | YY | YY | YY |
| `eu.amazon.nova-micro-v1:0` | YY | YY | YY |
| `eu.amazon.nova-pro-v1:0` | YY | YY | YY |
| `eu.anthropic.claude-haiku-4-5-20251001-v1:0` | YY | YY | YY |
| `eu.anthropic.claude-haiku-5-5` | YY | YY | YY |
| `eu.anthropic.claude-opus-4-5-20251101-v1:0` | YY | YY | YY |
| `eu.anthropic.claude-opus-4-6-v1` | YY | YY | YY |
| `eu.anthropic.claude-opus-4-7` | YY | YY | YY |
| `eu.anthropic.claude-opus-4-8` | YY | YY | YY |
| `eu.anthropic.claude-opus-5` | YY | YY | YY |
| `eu.anthropic.claude-opus-5-5` | YY | YY | YY |
| `eu.anthropic.claude-sonnet-4-5-20250929-v1:0` | XX | XX | XX |
| `eu.anthropic.claude-sonnet-4-6` | YY | YY | YY |
| `eu.anthropic.claude-sonnet-5` | YY | YY | YY |
| `eu.anthropic.claude-sonnet-5-5` | YY | YY | YY |
| `eu.mistral.pixtral-large-2502-v1:0` | YY | YY | YY |
| `eu.twelvelabs.pegasus-1-2-v1:0` | XX | XX | XX |
| `global.amazon.ergo-1.0` | YY | YY | YY |
| `global.anthropic.claude-fable-5` | XX | XX | XX |
| `global.anthropic.claude-fable-5-1` | XX | XX | XX |
| `global.anthropic.claude-fable-5-2` | XX | XX | XX |
| `global.moonshotai.kimi-k3` | YY | YY | YY |
| `global.moonshotai.kimi-k3.1` | YY | YY | YY |
| `global.openai.gpt-5.4` | YY | YY | YY |
| `global.openai.gpt-5.5` | YY | YY | YY |
| `global.openai.gpt-5.6-luna` | YY | YY | YY |
| `global.openai.gpt-5.6-sol` | YY | YY | YY |
| `global.openai.gpt-5.6-terra` | YY | YY | YY |
| `global.openai.gpt-6-astra` | YY | YY | YY |
| `global.openai.gpt-6-luna` | YY | YY | YY |
| `global.openai.gpt-6-sol` | YY | YY | YY |
| `global.openai.gpt-6.1-sol` | YY | YY | YY |
| `global.openai.gpt-6.1-terra` | YY | YY | YY |
| `global.openai.gpt-6.2-astra` | YY | YY | YY |
| `global.openai.gpt-6.2-sol` | YY | YY | YY |
| `global.openai.gpt-6.3-astra` | YY | YY | YY |
| `global.twelvelabs.pegasus-1-5-v1:0` | XX | XX | XX |
| `global.xai.grok-4.6` | YY | YY | YY |
| `global.xai.grok-4.7` | YY | YY | YY |
| `global.zai.glm-5.3` | XX | XX | XX |
| `global.zai.glm-5.4` | XX | XX | XX |
| `google.gemma-3-12b-it` | YY | YY | YY |
| `google.gemma-3-27b-it` | YY | YY | YY |
| `google.gemma-3-4b-it` | YY | YY | YY |
| `minimax.minimax-m2` | YY | YY | YY |
| `minimax.minimax-m2.1` | YY | YY | YY |
| `minimax.minimax-m2.5` | YY | YY | YY |
| `mistral.devstral-2-123b` | YY | YY | YY |
| `mistral.magistral-small-2509` | YY | YY | YY |
| `mistral.ministral-3-14b-instruct` | YY | YY | YY |
| `mistral.ministral-3-3b-instruct` | YY | YY | YY |
| `mistral.ministral-3-8b-instruct` | YY | YY | YY |
| `mistral.mistral-large-2402-v1:0` | YY | YY | YY |
| `mistral.voxtral-mini-3b-2507` | TY | TY | TY |
| `mistral.voxtral-small-24b-2507` | YY | YY | YY |
| `nvidia.nemotron-nano-12b-v2` | XX | XX | XX |
| `nvidia.nemotron-nano-3-30b` | YY | YY | YY |
| `nvidia.nemotron-nano-9b-v2` | YY | YY | YY |
| `nvidia.nemotron-super-3-120b` | YY | YY | YY |
| `openai.gpt-oss-120b` | YY | YY | YY |
| `openai.gpt-oss-120b-1:0` | YY | YY | YY |
| `openai.gpt-oss-20b` | YY | YY | YY |
| `openai.gpt-oss-20b-1:0` | YY | YY | YY |
| `openai.gpt-oss-safeguard-120b` | YY | YY | YY |
| `openai.gpt-oss-safeguard-20b` | YY | YY | YY |
| `qwen.qwen3-235b-a22b-2507` | YY | YY | YY |
| `qwen.qwen3-32b` | YY | YY | YY |
| `qwen.qwen3-32b-v1:0` | YY | YY | YY |
| `qwen.qwen3-coder-30b-a3b-instruct` | YY | YY | YY |
| `qwen.qwen3-coder-30b-a3b-v1:0` | YY | YY | YY |
| `qwen.qwen3-coder-next` | YY | YY | YY |
| `qwen.qwen3-next-80b-a3b` | YY | YY | YY |
| `qwen.qwen3-next-80b-a3b-instruct` | YY | YY | YY |
| `qwen.qwen3-vl-235b-a22b` | YY | YY | YY |
| `qwen.qwen3-vl-235b-a22b-instruct` | YY | YY | YY |
| `writer.palmyra-vision-7b` | YY | YY | YY |
| `zai.glm-4.6` | XX | XX | XX |
| `zai.glm-4.7-flash` | YY | YY | YY |
