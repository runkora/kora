# Inference gateway stack audit, 17 December 2026

## Result

The local cluster ran gateway revision `2d029d4e` with image digest `sha256:1d83550422293e05fb9b3303c1d8bea1fea698467ac665446a2097e11d9542e1`. We tested authenticated ingress with 80 Bedrock chat entries, including aliases, across Messages, Chat Completions and Responses, each buffered and streaming.

71 entries returned text and a terminal state on all six paths, up from 70 in the [initial audit](inference-gateway-audit-2026-12-16.md). Nemotron Nano 12B v2 completed all six this time. Of 480 requests, 423 contained the requested marker, three completed with different text, 48 encountered provider rejections and six hit the probe deadline. A stricter check of saved output found 394 exact matches after trimming whitespace. Of the 71 entries that completed every path, 61 returned an exact match on all six. These counts describe the original deployment. Subsequent probes require exact markers.

| Entries | Finding |
| --- | --- |
| Claude Fable 5, 5.1 and 5.2 | Provider rejected the default data retention mode. |
| GLM 5.3 and 5.4 | Provider reported account restrictions. |
| Dated Claude Sonnet 4.5 (20250929) | Legacy model access restriction. |
| TwelveLabs Pegasus 1.2 and 1.5 | The tested text API did not support these deployments. |
| GLM 4.6 | All six requests exceeded the 40 second client deadline. The cause remains open. |
| Voxtral Mini 3B | Buffered Messages, buffered Chat and streaming Responses returned different text. |

## Deployed agents and tool turns

Session Manager ran each harness in the local cluster. We checked for `GATEWAY_OK` and then `FOLLOWUP_OK` on a second turn in the same session. All six markers appeared in the run events. The usage API returned the following totals across the two turns.

| Harness | Identity mode | Deployment | Recorded tokens |
| --- | --- | --- | ---: |
| Claude Code | Delegated | GPT-5.4 | 38,094 |
| Codex | Autonomous | Nova Micro | 22,800 |
| OpenCode | Autonomous | Haiku | 24,750 |

Earlier starts after 10 or 40 seconds encountered HTTP 403 during provisioning. The probes waited 80 seconds for grant propagation on the final run. This is a test delay, with no production readiness guarantee. The deployed Codex session used the cluster path directly. The earlier laptop CLI check used a local relay for TLS. We removed the temporary agent types and 79 temporary virtual models. The authenticated model list again contained only `anthropic/haiku`. Provider retention and account settings were unchanged.

Tool checks covered these three models plus Ministral 3B and GPT-OSS 20B. Each test requested a function call, validated the arguments and returned a synthetic result using the call ID. No external tool ran. Of 30 tests, 28 passed on the first attempt. Streaming Chat with Ministral raised a JSON decoding error and buffered Chat with GPT-OSS failed an assertion. Both passed four targeted reruns each. The original failures remain unexplained. Haiku, GPT-5.4 and Ministral passed all nine simple structured output checks across the three APIs.

## Model metadata

Of the 80 enabled Bedrock chat entries, 78 matched advisory LiteLLM data and 68 matched an exact models.dev context estimate. Three had reviewed deployment specifications. These sets overlap. The Nova Micro route advertised a context of 128,000 tokens and a maximum of 10,000 output tokens. Provider listings, reviewed specifications and exact operator settings supply the limits in the user catalog. See [token limits and their sources](../guides/register-inference-provider.md#token-limits-and-their-sources).

The gateway cannot make a harness consume a new field. Codex and Claude Code warned about unfamiliar virtual IDs and inferred defaults in some runs. Review client context settings for virtual models before relying on automatic compaction.

## Fidelity and retries

A Chat sampling seed sent through the Messages bridge returned 400 under strict mode and 200 under compatible and best-effort mode. The loss header identified sampling. An invalid mode returned 400. Both a missing function call and an untranslatable file image returned 400 on Haiku and Nova Micro. The first-event deadline is two minutes and the upstream silence deadline is 90 seconds. These apply to streams. The sweep used its own shorter wall deadline. A circuit opens after five retryable failures and allows one recovery probe after 30 seconds, local to each gateway instance.

During the audit, a Codex follow-up exposed an SDK union ambiguity. The assistant message had a valid output text block in the wire JSON, but the SDK chose the easy input variant. The fix restores the assistant shape from the original message. A direct replay with an earlier assistant answer worked on Haiku, Nova Micro and GPT-5.4 in both buffered and streaming modes.

## Performance and commitments

A 128-message synthetic history with 128 tool calls and their results allocated about 158 KB per Messages to Responses conversion, down from 245 KB. The six-worker median in the before and after comparison was 46.1 and 31.9 microseconds per operation respectively. Repeat with `go test -run '^$' -bench ParallelToolHistory -benchmem -cpu 1,6 -benchtime=400ms -count=3 ./internal/inferencegw/providers/bridge` in `backend`. The cancellation fixture ran ten times with 128 concurrent streams under the race detector. This measures local conversion and cancellation, without establishing sustained provider capacity.

The [commitment ceiling](../guides/register-inference-provider.md#optional-monthly-commitment-ceiling) is off by default. Local PostgreSQL tests admitted ten of forty simultaneous attempts against a balance of ten attempts, replayed the same settlement eight times, and exercised disconnect retention, missing prices and UTC month rollover. The test ran three times with the race detector. The migration ran through the cluster hook. The shared development tenant remained unenrolled.

## Verification and boundaries

- The [probe instructions and dashboard](../../scripts/inference/README.md) cover API, CLI and deployed agent checks. The scheduled job runs offline. Live calls require explicit model selection and incur provider charges.
- The Prometheus exporter test checked the six series used in the dashboard. The local cluster exported OTLP. Grafana rendering was outside this check.
- The live policy suite passed seven cases. Two existing cases skip under [issue 713](https://github.com/runkora/kora/issues/713) because their grant fixtures require a system caller. The test now removes only a grant it created.
- The live provider was Bedrock in eu-west-1. Azure, Vertex and other compatible deployments only had local fixtures. A short synthetic marker does not validate the full context window, multimodal capabilities or all model-specific parameters.

The full local `make check-all` gate passed on the deployed revision. The PostgreSQL suite ran separately. Hosted checks vary with the base branch of each draft pull request.

## Client elapsed time

The probe requested a short marker with a 96 token output limit, raised to 320 for selected entries. It used four workers with two separate workers for slow entries. Times include client process startup and reading the entire response. Each cell summarizes 71 completed calls, excluding rejections and deadlines. These samples cannot establish time to first token or sustained throughput.

| API | Buffered p50 (s) | Buffered p95 (s) | Stream p50 (s) | Stream p95 (s) |
| --- | ---: | ---: | ---: | ---: |
| Messages | 0.80 | 2.08 | 0.70 | 1.56 |
| Chat Completions | 0.76 | 1.57 | 0.69 | 1.68 |
| Responses | 0.74 | 1.47 | 0.70 | 1.59 |

## Per-entry results

Each pair shows buffered then streaming. Y means text contained `OK` ignoring case and a terminal state was present. T means different text with a terminal state. X means a provider rejection. D means the client deadline expired.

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
| `mistral.voxtral-mini-3b-2507` | TY | TY | YT |
| `mistral.voxtral-small-24b-2507` | YY | YY | YY |
| `nvidia.nemotron-nano-12b-v2` | YY | YY | YY |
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
| `zai.glm-4.6` | DD | DD | DD |
| `zai.glm-4.7-flash` | YY | YY | YY |
