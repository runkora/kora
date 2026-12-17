# Register an inference provider

Register each model provider with an `InferenceProvider` resource in the runkora system namespace (`kora-system` by default). The provider's name is `<type>:<metadata.name>`, for example `compatible:openrouter`. Changes to the resource or its Secret apply without a restart.

Store credentials in a Secret in the same namespace. Label it `runkora.io/inference-provider=true` and reference it from the resource.

## Register OpenRouter or any compatible endpoint

The `compatible` type registers any endpoint that serves OpenAI chat completions, Responses or embeddings, or Anthropic Messages. Examples are OpenRouter, OpenAI, Anthropic and vLLM.

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: openrouter
  namespace: kora-system
  labels:
    runkora.io/inference-provider: "true"
stringData:
  apiKey: sk-or-v1-...
---
apiVersion: runkora.io/v1alpha1
kind: InferenceProvider
metadata:
  name: openrouter
  namespace: kora-system
spec:
  type: compatible
  displayName: OpenRouter
  models:
    - anthropic/claude-haiku-4.5
    - openai/gpt-oss-20b
  compatible:
    baseURL: https://openrouter.ai/api/v1
    apis:
      - chatCompletions
      - responses
      - messages
    apiKeySecretRef:
      name: openrouter
      key: apiKey
```

**Fields**

- `apis`: the APIs the endpoint serves. One or more of `chatCompletions`, `responses`, `embeddings`, `messages` and `systemone`. See [Register a decision model](#register-a-decision-model).
- `baseURL`: the endpoint's API root, over `http` or `https`. For example `https://openrouter.ai/api/v1`. It must end in `/v1` when `apis` includes `messages`.
- `apiKeySecretRef`: the Secret and key that hold the API key. Omit it for an endpoint without authentication.
- `models`: the models the provider offers. Omit it to offer every model the endpoint lists. Required when the endpoint has no model list.
- `decisionModels`: model ids served on `systemone` by an endpoint that serves chat models too and does not mark its decision models. Requires `systemone` in `apis`. See [Register a decision model](#register-a-decision-model).

**APIs the endpoint does not serve**

List only APIs the upstream implements. The gateway prefers a listed API, then tries the following translations in order of preference. It selects one transport before sending the request.

| Incoming API | First alternative | Second alternative |
| --- | --- | --- |
| `chatCompletions` | `messages` | `responses` |
| `responses` | `chatCompletions` | `messages` |
| `messages` | `chatCompletions` | `responses` |

All three support streaming. Embeddings and System One require a matching API. For a mixed provider, declare separate resources if models support different APIs. The list applies to every chat model on that endpoint.

Use inline conversation history and function tools for portability. A translated call may lose cache placement hints or provider-specific thinking settings. Responses hosted tools and stored conversation references require native support. See [protocol compatibility](../adr/2026-12-16-inference-protocol-compatibility.md).

**Common endpoints**

- Anthropic API: `baseURL` is `https://api.anthropic.com/v1`. `apis` is `messages`.
- OpenAI API: `baseURL` is `https://api.openai.com/v1`. `apis` is `chatCompletions`, `responses` and `embeddings`.

## Send extra request headers

Some endpoints need more than the API key, such as an `anthropic-beta` flag or an organisation id. Set them in `compatible.headers`. The gateway sends them on every request to the endpoint, including the model list.

```yaml
spec:
  type: compatible
  compatible:
    baseURL: https://api.anthropic.com/v1
    apis:
      - messages
    apiKeySecretRef:
      name: anthropic
      key: apiKey
    headers:
      - name: anthropic-beta
        value: prompt-caching-2024-07-31
      - name: x-organization
        valueFrom:
          name: anthropic
          key: organization
```

**Fields**

- `name`: the header name.
- `value`: an inline value. Use it for values that are not sensitive.
- `valueFrom`: a key of a Secret labelled `runkora.io/inference-provider=true`. Set exactly one of `value` and `valueFrom`. The gateway reloads the headers when the Secret changes.
- At most 20 headers. Header names are case-insensitive and must be unique. A header can replace an SDK default such as `anthropic-version`.
- These names are rejected, in any case: `authorization`, `x-api-key`, `proxy-authorization`, `host`, `content-length`, `content-type`, `accept`, `transfer-encoding` and `connection`. Credentials come from `apiKeySecretRef`.
- Header values never appear in the provider status or events.
- Only `compatible` providers take `headers`.

## Register Ollama

Ollama serves all four APIs:

```yaml
apiVersion: runkora.io/v1alpha1
kind: InferenceProvider
metadata:
  name: ollama
  namespace: kora-system
spec:
  type: compatible
  models:
    - gpt-oss:20b
    - nomic-embed-text:latest
  compatible:
    baseURL: http://ollama.example.internal:11434/v1
    apis:
      - chatCompletions
      - responses
      - embeddings
      - messages
```

## Register AWS Bedrock

```yaml
apiVersion: runkora.io/v1alpha1
kind: InferenceProvider
metadata:
  name: aus
  namespace: kora-system
spec:
  type: bedrock
  bedrock:
    region: ap-southeast-2
    assumeRoleARN: arn:aws:iam::123456789012:role/kora-bedrock
    externalID: kora
```

**Fields**

- `region`: the AWS region.
- `credentials.secretRef`: a labelled Secret with `accessKeyID`, `secretAccessKey` and optional `sessionToken`. Omit it to use the gateway's workload identity, which is IRSA or EKS Pod Identity on the `kora-inference-gateway` ServiceAccount.
- `assumeRoleARN`: a role to assume, for example in another account. Optional.
- `externalID`: the external ID the role requires. Optional.
- `roleSessionName`: the session name. Optional. The default is `kora-inference-gateway`.

For local development, `make cluster-bedrock-creds` creates one Bedrock provider per alias in `BEDROCK_ACCOUNTS` in `.env`. It stores your AWS SSO session in the Secret `kora-bedrock-credentials`. `make up` runs it.

## Register Google Vertex AI

```yaml
apiVersion: runkora.io/v1alpha1
kind: InferenceProvider
metadata:
  name: gcp
  namespace: kora-system
spec:
  type: vertexai
  vertexai:
    projectID: my-project
    location: us-central1
    anthropicLocation: us-east5
    credentialsSecretRef:
      name: vertex-sa
      key: key.json
```

**Fields**

- `projectID`: the Google Cloud project.
- `location`: the region.
- `anthropicLocation`: the region for Claude models. Optional.
- `credentialsSecretRef`: a labelled Secret and key holding a service account key. Omit it to use GKE Workload Identity.

## Register Azure AI

```yaml
apiVersion: runkora.io/v1alpha1
kind: InferenceProvider
metadata:
  name: eastus
  namespace: kora-system
spec:
  type: azure
  azure:
    endpoint: https://my-resource.openai.azure.com
    apiVersion: "2024-10-21"
    anthropicEndpoint: https://my-resource.services.ai.azure.com/anthropic
    apiKeySecretRef:
      name: azure-ai
      key: apiKey
```

**Fields**

- `endpoint`: the Azure OpenAI resource endpoint.
- `apiVersion`: the Azure OpenAI API version.
- `anthropicEndpoint`: the endpoint for Claude models. Optional.
- `apiKeySecretRef`: the Secret and key that hold the API key.

## Register a decision model

The gateway serves decision models at `POST /v1/systemone` in the System One API format. Add `systemone` to `apis` on any `compatible` provider whose endpoint serves that API. The gateway calls `<baseURL>/systemone`. Bedrock, Vertex AI and Azure do not serve `systemone`.

**Endpoint with decision models only**

Every model the provider lists is a decision model. This example registers TypeSafe:

```yaml
apiVersion: runkora.io/v1alpha1
kind: InferenceProvider
metadata:
  name: typesafe
  namespace: kora-system
spec:
  type: compatible
  displayName: TypeSafe
  compatible:
    baseURL: https://api.typesafe.ai/v1
    apis:
      - systemone
    apiKeySecretRef:
      name: typesafe
      key: apiKey
```

**Endpoint with chat and decision models**

For OpenRouter, add `systemone` to the `apis` of the provider that already serves its chat models:

```yaml
  compatible:
    baseURL: https://openrouter.ai/api/v1
    apis:
      - chatCompletions
      - responses
      - systemone
```

The gateway marks a model as a decision model when the endpoint's model list declares `decisions` in `architecture.output_modalities`. OpenRouter does. For an endpoint without that metadata, such as Ollama, list the decision models in `decisionModels`:

```yaml
  compatible:
    baseURL: http://ollama.example.internal:11434/v1
    apis:
      - chatCompletions
      - systemone
    decisionModels:
      - clef
```

A decision model is served only on `/v1/systemone`. Chat models are not served there.

**Offer the model**

Create a virtual model routed to the decision model and grant its scope, as in [Offer a model to agents](#offer-a-model-to-agents). `GET /v1/models` lists the virtual model with the `decision` capability. `GET /v1/models?capability=decision` lists only decision models.

**Call the model**

A call needs the `inference:invoke` scope and the model scope `inference:<family>:<name>:use`. The gateway replaces `model` with the target's model id and forwards the rest of the body unchanged:

```bash
curl -s https://<gateway>/v1/systemone \
  -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "decide/jev",
    "state": {"subject": "Refund not received"},
    "questions": {"urgent": {"type": "noul", "instructions": "Is this urgent?"}}
  }'
```

- The route does not stream, and the request body limit is 10 MB.
- Each attempt times out after 15 seconds. A caller may set `X-Kora-Decision-Timeout` in whole seconds, up to `inferenceGateway.maxDecisionTimeoutSecs` (60 by default). A value that is not a positive whole number returns 400. A timeout, a 429 or a 5xx from the endpoint fails over to the next route in the virtual model.
- A successful response carries the usage row's ID in `X-Kora-Usage-Id` and its estimated cost in `X-Kora-Cost-USD`. `X-Kora-Cost-USD` is absent when the model has no price.
- An endpoint 400 or 422 returns with the endpoint's message. An endpoint 401 or 403 returns 503 `provider_error`.
- Errors use the gateway's envelope (`code`, `message`).

## Network access

The gateway's network policy allows outbound traffic on port 443. For a model server outside the cluster on another port, add its address and port to `networkPolicy.externalServices`. The gateway reaches a model server inside the cluster only on port 443.

The operator creates an Istio ServiceEntry, `inference-provider-<name>`, for each provider's hosts. Deleting the provider deletes it.

For local development, `make up` adds Ollama on the host. Use `baseURL: http://host.k3d.internal:11434/v1`.

## Check a provider

```bash
kubectl get inferenceproviders -n kora-system
```

- `Ready`: the gateway loaded the provider.
- `Invalid`: the `Loaded` condition gives the reason. For example a missing Secret, a missing key or an unlabelled Secret.

The cluster rejects a resource outside `kora-system` or without the block for its `type`.

Provider health shows the model count, the last discovery and any upstream error. It appears in:

- the dashboard: **Catalog**, **Providers**
- the API: `GET /v1/catalog/providers`
- the kora MCP tool: `models.providers.status`

## Offer a model to agents

1. Find the model under **Provider Catalog**.
2. Create a virtual model routed to it, on the Catalog page or with `models.virtual.create`.
3. Grant `inference:<family>:<name>:use`.

To define virtual models in Git, use `VirtualModel` resources as described in [Declarative resources](declarative-resources.md#offer-a-model).

## List models by capability

`GET /v1/models` accepts an optional `capability` parameter. It keeps models whose capabilities include any requested value. Repeat the parameter or separate values with commas. Valid values are `chat`, `embedding`, `image`, `video`, `rerank`, `audio` and `decision`. An unknown value returns `400` with code `invalid_request`. Without the parameter the list is unchanged.

```bash
curl -H "Authorization: Bearer $TOKEN" "$API/v1/models?capability=embedding"
```

## Prices

- Bedrock, Vertex AI and Azure: synced automatically.
- `compatible` endpoints that publish prices in `/models`, such as OpenRouter: synced on each discovery.
- Other endpoints, such as Ollama, vLLM and TypeSafe: set a price override per model, on the Catalog page or with `models.pricing.set_override`. An override applies at the next pricing refresh, up to an hour later.

An unpriced model records zero estimated cost under ordinary budgets. The optional monthly commitment ceiling rejects unpriced attempts.

An override always wins over a synced price.

## Reference

- [Inference gateway](../architecture/inference-gateway.md): routing and the model catalogue.
- [CRD-driven inference providers](../adr/2026-10-01-crd-inference-providers.md): the design and its decisions.

## Token limits and their sources

`GET /v1/models` reports `context_length`, `max_input_tokens` and `max_output_tokens` independently. A missing field is unknown. Input and output may share a window. The gateway takes the minimum for each field across eligible routes and omits a field when an eligible fallback lacks it.

`GET /v1/catalog/provider-models` shows the evidence under `metadata`. A provider listing, a reviewed specification or a deployment setting can supply a limit. Settings can lower a known limit. They cannot raise it. For a private deployment, configure its exact provider and model ID through Helm.

```yaml
inferenceGateway:
  configOverrides:
    cmd/inference-gateway:
      catalog:
        modelLimits:
          - provider: "azure:internal"
            modelID: coding-prod
            limits:
              contextLength: 65536
              maxOutputTokens: 8192
```

These values describe the deployment. They do not truncate requests. A deployment name may point to a new revision, so review its settings when repointing it.

For Bedrock, `metadata.advisory` reads the existing [LiteLLM catalog](https://github.com/BerriAI/litellm/blob/main/model_prices_and_context_window.json) by transport and exact upstream ID. It expires 72 hours after the last successful in-memory refresh. `metadata.context_estimate` comes from an exact Bedrock ID in a reviewed [models.dev](https://models.dev/) snapshot. Estimates expire after 90 days. Refresh the numeric snapshot with `scripts/update-inference-context.sh` and review the diff, especially changed revisions. Supply the source date in `AS_OF` when regenerating from a local file. The gateway excludes advisory limits and capability estimates from billing, authorization and admission. LiteLLM supplies prices separately. No request content or private model IDs are sent to either catalog.

### Translation controls

Send `X-Kora-Translation: strict` to reject known losses before upstream dispatch. The default `compatible` mode reports optional omissions such as unsupported cache hints and optional hosted tools. Use `best_effort` to additionally allow unknown optional tool types on Responses. Required tool choices cannot opt out. A request to store a response requires a route that supports storage. A translated request with `store: true` cannot silently lose that instruction. Read all `X-Kora-Translation-Loss` response header values, including on streams. A missing header means the gateway detected no tracked loss. It cannot guarantee identical model behavior.

### Optional monthly commitment ceiling

Add `commitmentCeilings` to the gateway service configuration. Leave the list empty for ordinary hierarchical policy checks. Each maximum uses millionths of a US dollar and must cover an entire connector attempt, including automatic retries. Use only reviewed, deployment-specific bounds. A Messages, Chat Completions or Responses attempt holds the larger of this maximum and the request's worst case. The worst case counts each body byte as an input token and the output limit of each choice as output tokens. A request without an output limit is refused unless the deployment documents one.

```yaml
commitmentCeilings:
  - tenantID: example-tenant
    monthlyMicros: 100000000
    deployments:
      - provider: bedrock:bedrock
        modelID: eu.amazon.nova-micro-v1:0
        maximumMicros: 1000000
```

These numbers illustrate the configuration shape. Obtain the tenant ID from the verified identity and the exact provider and model from the provider catalog. An enrolled tenant requires a price and a maximum for each deployment it uses, including fallback targets. The gateway skips a target with a missing bound or unknown price. It can try another authorized deployment with its own reservation. An unavailable ledger or no eligible priced and bounded deployment returns HTTP 503. Exhausted commitments return HTTP 403.

Activate on all replicas together after migrations and allow for spend before activation. Check `inference_commitments` for unsettled attempts. A known local refusal releases its hold. A successful metered request settles at the rounded-up estimated charge, including a verified zero rate. Missing usage retains the hold. A settlement above the certified maximum produces an error log. Uncertain attempts retain their entire maximum for that UTC month. Monitor settlements exceeding their configured maximum and correct the deployment bounds before further use. The ceiling governs commitments, and depends on the accuracy of operator bounds and prices. It does not replace principal, role, tenant, delegation or run policy.
