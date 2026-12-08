import type { AgentFramework } from './agent-frameworks';

// ── Shared API types ─────────────────────────────────────────────────────────
//
// These interfaces mirror Go backend JSON response shapes exactly.
// Field names match json tags — do not rename without updating the backend.

/** Where an item came from: the API, or a declarative resource (read-only here). */
export type ResourceSource = 'api' | 'crd';

export interface HealthResponse {
  status: string;
  /** Human-readable service name, e.g. "kora-identity". */
  service: string;
  timestamp: string;
}

// ── Inference Gateway — /v1/models ────────────────────────────────────────────

/**
 * Content type that a model can accept as input or produce as output.
 * Mirrors Go: inferencegw.Modality
 */
export type Modality = 'text' | 'image' | 'embedding' | 'audio' | 'video';

/**
 * Wire protocol used to call a chat model.
 * Mirrors Go: inferencegw.APIDialect
 */
export type APIDialect = 'openai' | 'anthropic' | 'responses';

/**
 * Endpoint family a model belongs to.
 * Mirrors Go: inferencegw.ModelCapability
 *
 * Three-layer taxonomy (matches docs/adr/2026-03-31-tenant-registration-and-oidc-provider-binding.md / docs/adr/2026-03-31-helm-chart-distribution-and-gitops-repository-structure.md):
 *   ModelCapability — what endpoint family?    (chat, embedding, image, …)
 *   APIDialect      — which wire format?       (openai, anthropic) [chat only]
 *   Modality        — what physical I/O types? (text, image, embedding, …)
 */
export type ModelCapability =
  | 'chat' // POST /v1/chat/completions or /v1/messages
  | 'embedding' // POST /v1/embeddings (handler not yet active)
  | 'image' // POST /v1/images/generations (handler not yet active)
  | 'video' // async video generation (no standard endpoint yet)
  | 'rerank' // POST /v1/rerank (handler not yet active)
  | 'audio' // TTS / live audio (no standard endpoint yet)
  | 'decision'; // POST /v1/systemone

/** Effective per-million-token prices for a virtual model. */
export interface ModelObjectPricing {
  /** Effective per-1M token input cost (0 for free-tier; absent only when non_token_only). */
  effective_input_cost_per_1m?: number;
  /** Effective per-1M token output cost (0 for free-tier; absent only when non_token_only). */
  effective_output_cost_per_1m?: number;
  cache_read_cost_per_1m?: number;
  cache_write_cost_per_1m?: number;
  // Non-token dimensions — absent when zero:
  image_input_cost?: number;
  image_output_cost?: number;
  request_input_cost?: number;
  request_output_cost?: number;
  second_input_cost?: number;
  second_output_cost?: number;
  audio_input_cost_per_1m?: number;
  audio_output_cost_per_1m?: number;
  /**
   * True when the VM has no token-priced routes and pricing reflects
   * non-token dimensions only. Token cost fields will be absent.
   */
  non_token_only?: boolean;
}

/** Raw model object returned by the inference gateway. */
export interface ModelObject {
  id: string;
  object: string;
  created: number;
  owned_by: string;
  /** Canonical vendor/model-family identifier used for policy scope (e.g. "anthropic", "google", "meta"). */
  family: string;
  display_name: string;
  status: 'available' | 'unavailable';
  aliases: string[];
  input_modalities: Modality[];
  output_modalities: Modality[];
  /** Only populated for models with CapabilityChat. */
  dialects: APIDialect[];
  /** Absent when the model has no capabilities: the gateway omits an empty list. */
  capabilities?: ModelCapability[];
  /** Effective pricing derived from the lowest-cost enabled route. Absent when no pricing data exists. */
  pricing?: ModelObjectPricing;
}

/** Top-level response from GET /v1/models. */
export interface ModelsListResponse {
  object: 'list';
  data: ModelObject[];
}

// ── Identity — /api/v1/identity/tokens ───────────────────────────────────────

/**
 * A Personal Access Token summary as returned by LIST.
 * The raw token value is never included — it is only returned once on creation.
 * Mirrors Go: identity.PATSummary
 */
export interface PAT {
  id: string;
  name: string;
  scopes: string[];
  expires_at: string;
  created_at: string;
  revoked_at: string | null;
}

/** Request body for creating a new PAT. Mirrors Go: identity.CreatePATRequest */
export interface CreatePATRequest {
  name: string;
  /** Optional. Defaults to 90 days on the backend. Max 365. */
  expires_in_days?: number;
  scopes: string[];
}

/**
 * Response from POST /tokens — includes the raw `kora_<jwt>` token.
 * This is the only time the token is returned; it cannot be retrieved again.
 * Mirrors Go: identity.CreatePATResponse
 */
export interface CreatePATResponse {
  id: string;
  name: string;
  /** Raw PAT string (`kora_<jwt>`). Store it securely — shown once only. */
  token: string;
  scopes: string[];
  expires_at: string;
  created_at: string;
}

/** Request body for PATCH /tokens/{id}/scopes. Mirrors Go: identity.UpdatePATScopesRequest */
export interface UpdatePATScopesRequest {
  scopes: string[];
}

/** Top-level response from GET /tokens. Mirrors Go: identity.ListPATsResponse */
export interface ListPATsResponse {
  tokens: PAT[];
}

// ── Scopes Explain (policy-service) ──────────────────────────────────────────

export interface GrantDetail {
  grant_id: string;
  scopes: string[];
}

export interface RoleDetail {
  role: string;
  scopes: string[];
}

export interface ScopesExplainResponse {
  principal_type: string;
  principal_id: string;
  tenant_id: string;
  from_roles: RoleDetail[];
  from_grants: GrantDetail[];
  effective_scopes: string[];
  evaluated_at: string;
}

// ── Agents — /api/agents ──────────────────────────────────────────────────────

/** Execution framework the agent type targets. Defined in agent-frameworks.ts. */
export type { AgentFramework };

/** Lifecycle state of an AgentType resource. Mirrors Go: agents.AgentTypeState */
export type AgentTypeState = 'provisioning' | 'active' | 'deleting';

/**
 * An agent type's identity model — who the agent acts as. Chosen at creation
 * and immutable afterwards (docs/adr/2026-07-23-delegated-agent-identity.md).
 *   autonomous — acts as itself, on its own grants; automated sources may start it.
 *   delegated  — acts on behalf of the person who runs it, bounded by their
 *                access ∩ the agent's grants; startable by people only; runs
 *                are private to the starter + tenant admins.
 * Mirrors Go: agents.IdentityMode
 */
export type AgentIdentityMode = 'autonomous' | 'delegated';

/** Lifecycle state of a single Run. Mirrors Go: agents.RunState */
export type RunState =
  | 'pending'
  | 'starting'
  | 'active'
  | 'idle'
  | 'completing'
  | 'completed'
  | 'failed'
  | 'budget_exhausted'
  | 'terminated';

/**
 * An agent type's outbound egress posture — the reachability gate for its
 * sandboxes. Mirrors Go: agents.ConnectivityMode.
 *   none      — no external egress (deny-by-default)
 *   whitelist — egress only to the listed host patterns
 *   open      — egress to any host
 */
export type ConnectivityMode = 'none' | 'whitelist' | 'open';

/**
 * Connectivity posture. `hosts` is consulted only in whitelist mode and holds
 * host patterns (exact, "*", or "*.suffix"), IPv4/DNS only.
 * Mirrors Go: agents.Connectivity
 */
export interface Connectivity {
  mode: ConnectivityMode;
  hosts?: string[];
}

/**
 * A connector attaches a registered credential connection to an agent type and
 * the actions the agent may invoke through it. Compiles (server-side) to
 * connection:<connection>:<action> grants — the credential parallel to how
 * connectivity compiles hosts to egress:<host>:connect.
 * Mirrors Go: agents.Connector
 */
export interface Connector {
  connection: string;
  actions: string[];
  /**
   * Optional narrowing to specific upstream resources (the adapter's qualifier
   * dimension — repositories, namespaces). Omitted = all resources; the
   * compiled scopes stay unqualified. Mirrors Go: agents.Connector.
   */
  resources?: string[];
}

/**
 * A connection's resource-qualifier dimension, as declared by its adapter:
 * the dimension's name ("repository", "namespace") an attachment narrows to.
 * Mirrors Go: agents.ConnectionQualifierEntry.
 */
export interface ConnectionQualifierEntry {
  name: string;
  description: string;
}

/**
 * A connection available to attach as a connector, as surfaced by the egress
 * gateway's GET /connections. `actions` is the connection's scope ceiling — the
 * set of actions an agent may be granted through it. `baseline` lists the
 * action fragments the backend adds automatically at attachment (always
 * unqualified). `qualifier` is present only for adapters with a resource
 * dimension.
 */
export interface ConnectionCatalogEntry {
  name: string;
  adapter: string;
  actions: string[];
  baseline: string[];
  qualifier?: ConnectionQualifierEntry | null;
  /** The Integration that owns the connection. Absent for a standalone connection. */
  integration?: string;
}

/**
 * One tool in the MCP tool-gateway catalog — the read-only projection the
 * gateway rebuilds on each introspection. `scope` is the mcp:<server>:<tool>:use
 * scope a principal must hold to call it; `server_slug` is the MCPServer name.
 */
export interface McpCatalogTool {
  tenant_id: string;
  server_slug: string;
  tool_name: string;
  scope: string;
  description: string;
}

/**
 * One MCP server visible to a tenant, from the tool-gateway's /v1/servers.
 * `caller_identity` is "forward" when the gateway acts AS the caller against
 * the upstream (global servers only); `global` is true for platform servers.
 */
export interface McpServer {
  name: string;
  display_name: string;
  description: string;
  transport: string;
  caller_identity: string;
  endpoint: string;
  global: boolean;
  /** The Integration that owns the server. Absent for a standalone server. */
  integration?: string;
  tool_count: number;
  /** The distinct tool domains (first path segment), e.g. ["agents","policy"]. */
  domains: string[];
  /** RFC3339 timestamp of the last introspection, or "" if never. */
  last_synced: string;
  /** Coarse health: "healthy" | "stale" | "unknown". */
  status: string;
}

/**
 * An Environment is a prepackaged sandbox: a registered sandbox image, a size,
 * and the egress hosts and connectors of every agent it is attached to.
 * Mirrors Go: agents.Environment. See docs/adr/2026-10-03-sandbox-environments.md.
 */
export interface Environment {
  id: string;
  tenant_id: string;
  /** What agents select the environment by. It cannot change after create. */
  slug: string;
  /** The environment's name for people. */
  name: string;
  description: string;
  /** SandboxImage name in the tenant namespace. */
  sandbox_image: string;
  size: EnvironmentSize;
  /** Egress host patterns this environment grants (exact, "*", or "*.suffix"). */
  egress_hosts: string[];
  /** Credential connectors this environment grants. */
  connectors: Connector[];
  created_at: string;
  updated_at: string;
  /** "crd" when the item is declared in the configuration repository and read-only here. */
  source?: ResourceSource;
  /** The repository that drives a declared item, if its resource names one. */
  repository?: string;
}

/** A sandbox's CPU, memory and local disk as Kubernetes quantities, e.g. "2", "4Gi". */
export interface EnvironmentSize {
  cpu: string;
  memory: string;
  disk: string;
}

/**
 * The platform's default and maximum environment sizes, from
 * GET /api/v1/environment-sizes. Mirrors Go: agents.EnvironmentSizes.
 */
export interface EnvironmentSizes {
  default: EnvironmentSize;
  max: EnvironmentSize;
}

/** Top-level response from GET /api/v1/environments. */
export interface EnvironmentsListResponse {
  environments: Environment[];
}

/** Request body for POST/PUT /api/v1/environments; PUT replaces in full except the slug. Empty image and size
 * fields take kora-base and the platform default, and a size above the maximum gets a 400. A create without a
 * slug derives one from the name, and an update with a different slug gets a 400. */
export interface EnvironmentRequest {
  slug?: string;
  name: string;
  description: string;
  sandbox_image: string;
  size: EnvironmentSize;
  egress_hosts: string[];
  connectors: Connector[];
}

/**
 * A sandbox image a platform team registered in the tenant. Only a valid image
 * can back an environment. Mirrors Go: agents.SandboxImageView.
 */
export interface SandboxImage {
  name: string;
  description: string;
  image: string;
  digest?: string;
  valid: boolean;
  /** Why an invalid image cannot be selected. */
  problem?: string;
  warm: boolean;
}

/** An environment attached to an agent type. Exactly one attached environment is the default. */
export interface AgentEnvironment {
  environment_id: string;
  is_default: boolean;
}

/**
 * An AgentType defines the configuration template for a class of agents.
 * Mirrors Go: agents.AgentType
 */
export interface AgentType {
  id: string;
  tenant_id: string;
  name: string;
  slug: string;
  description: string;
  system_prompt: string;
  framework: AgentFramework;
  /** Identity model — immutable after creation. Absent on pre-migration payloads (= autonomous). */
  identity_mode?: AgentIdentityMode;
  grant_scopes: string[];
  connectivity: Connectivity;
  connectors?: Connector[];
  /** Governed MCP tools the agent may call (mcp:<server>:<tool>:use). */
  mcp_tools?: string[];
  max_concurrent_runs: number;
  /** Loop-guard thresholds; an absent field takes the platform default. */
  guardrails?: AgentTypeGuardrails;
  state: AgentTypeState;
  created_at: string;
  updated_at: string;
  /** Optional model identifier, e.g. "anthropic/claude-sonnet-4-6". */
  model_id?: string;
  /** Budget on the agent's policy grant. Present on detail reads when configured. */
  budget?: AgentBudget;
  /** Attached environments. None means the agent runs on the kora base image. */
  environments?: AgentEnvironment[];
  /** Slugs of the skill bundles assigned to the agent, in slug order. */
  bundles?: string[];
  /** Whether the caller may start a run of this agent. Set on reads. */
  can_run?: boolean;
  /** Whether the caller may change this agent. Set on reads. */
  can_edit?: boolean;
  /** Whether the caller may delete this agent. Set on reads. */
  can_delete?: boolean;
  /** "crd" when the item is declared in the configuration repository and read-only here. */
  source?: ResourceSource;
  /** The repository that drives a declared item, if its resource names one. */
  repository?: string;
}

/**
 * Spending configuration applied to the agent's policy grant.
 * Mirrors Go: agents.AgentBudget. Both limits zero/absent = no budget.
 */
export interface AgentBudget {
  /** Per-window ceiling in USD (0/absent = none). */
  limit_usd?: number;
  /** "weekly" or "monthly" (default monthly). */
  reset_cadence?: string;
  /** Per-run ceiling in USD for agent runs (0/absent = none). */
  per_run_limit_usd?: number;
}

/** A source's kind, and the kind of the outside object it is about. */
type RunSourceKind =
  'trigger' | 'pull_request' | 'repository' | 'branch' | 'issue' | 'thread' | 'link';

/** Where a run came from: a link to what a trigger delivery named, or to what another run in its link chain holds. Mirrors Go: agents.RunSource */
export interface RunSource {
  kind: RunSourceKind;
  url: string;
  label: string;
  /** The system the link points into; picks the chip's icon. */
  provider?: 'github' | 'slack' | 'alertmanager' | 'plane' | 'gitlab' | 'atlassian';
  /** The outside object the link is about, by its tenant-wide key. */
  object?: {
    key: string;
    kind: RunSourceKind;
    ref?: string;
    linkable: boolean;
    external_id?: string;
  };
  /** How kora obtained the source. Absent reads as direct. */
  origin?: 'direct' | 'observed' | 'inferred' | 'inherited';
  /** The run an inherited source was copied from. */
  from_run?: string;
}

/** The person or agent who sent a message to a run. Absent on trigger messages and older runs. */
export interface RunMessageSender {
  id: string;
  /** The sender's principal type: USER or AGENT. */
  type: string;
  name: string;
}

/**
 * The outside account behind the delivery that started a run, and the person it was matched to.
 * Mirrors Go: agents.RunSender.
 */
export interface RunSender {
  external_id: string;
  /** The account's name in the outside system. */
  name?: string;
  /** Set when `match` is link or email. */
  user_id?: string;
  /** The matched person's display name. */
  user_name?: string;
  match: 'link' | 'email' | 'none';
  /** The provider of the source's integration, such as github or slack. */
  provider?: string;
}

/**
 * The event behind a trigger message, as the provider adapter summarized it at ingest.
 * Mirrors Go: agents.RunEventSummary (docs/adr/2026-11-11-run-page-record.md).
 */
export interface RunEventSummary {
  /** `external_id` is the account's id in the outside system, when the source reports one. Never shown. */
  actor: { name: string; kind: 'person' | 'bot' | 'system'; url?: string; external_id?: string };
  /** "commented on", "opened", "fired". */
  verb: string;
  object: { label: string; url?: string };
  /** Text a person wrote, such as a comment or an issue body. */
  quote?: string;
  preview?: {
    title: string;
    facts?: string[];
    added?: number;
    removed?: number;
    /** `tone` is good or bad news; a neutral state such as closed or draft has none. */
    status?: { label: string; tone?: 'ok' | 'bad' };
  };
}

/** The budget that stopped a budget_exhausted run. */
export interface RunBudgetStop {
  /** The ceiling's level: principal, role_pool, tenant, run, delegator or delegator_run. */
  scope: string;
  /** The ceiling's id: a principal, role, tenant or run. Never shown. */
  owner: string;
  /** Whose budget it is, by name; empty when there is no name to give. */
  owner_name: string;
  /** The budget's period as the gateway sends it: weekly, monthly or run. */
  window: string;
  limit_usd: number;
  /** When the budget resets; absent for a run's own ceilings. */
  resets_at?: string;
}

/** Payload of a `human_message` run event. */
export interface HumanMessagePayload {
  content: string;
  sender?: RunMessageSender;
  /** Set on the first message of a trigger-started run. */
  event?: RunEventSummary;
}

/** Payload of a `trigger_message` run event: a trigger's delivery sent to a working run. */
export interface TriggerMessagePayload {
  content: string;
  trigger_id?: string;
  trigger_name?: string;
  event?: RunEventSummary;
  /** Who caused that delivery, with the matched person's name. Set when its source belongs to an integration. */
  sender?: RunSender;
}

/** Payload of a `run_state` run event. */
export interface RunStatePayload {
  state: RunState;
  /** Set on a move to budget_exhausted when the gateway named the ceiling. */
  budget?: RunBudgetStop;
}

/** Payload of a `sandbox_environment` run event: where the run's sandbox started. */
export interface SandboxEnvironmentPayload {
  action: string;
  environment: string;
  image: string;
}

/**
 * A single execution of an AgentType.
 * Mirrors Go: agents.Run
 */
export interface Run {
  id: string;
  tenant_id: string;
  agent_type_id: string;
  state: RunState;
  /** The bound pool pod the run was placed on, empty before placement. */
  pod_name: string;
  created_by: string;
  started_at: string | null;
  completed_at: string | null;
  created_at: string;
  updated_at: string;
  /** Number of tool calls made during this run, if available. */
  tool_calls?: number;
  /** Inference totals summed over the run's requests; a live run reports its total so far. */
  usage?: {
    cost_usd: number;
    /** Uncached input tokens. */
    input_tokens: number;
    output_tokens: number;
    /** Cached input tokens read and written; absent from older servers. */
    cache_read_tokens?: number;
    cache_creation_tokens?: number;
    request_count: number;
  };
  /** LLM-generated one-sentence summary of the run's task intent, if available. */
  summary?: string | null;
  /** The run's W3C trace ID; null when the run was not sampled. */
  trace_id?: string | null;
  /** sha256 hex digest of the agent's effective config when the run started; null before its first start attempt. */
  agent_config?: string | null;
  /** The bundles and skills the run started with. Absent before the run's session is created. */
  skills?: RunSkills;
  /**
   * Present when a trigger started this run. trigger_name, trigger_kind and delivery_id are
   * omitted when unknown; absent entirely for human-started runs.
   */
  started_by?: {
    trigger_id: string;
    trigger_name?: string;
    trigger_kind?: TriggerKind;
    delivery_id?: string;
    /** Who caused the delivery, when the trigger's source belongs to an integration. */
    sender?: RunSender;
  };
  /** Links to what started the run and what later deliveries joined to it; empty when none recorded. */
  sources?: RunSource[];
  /** The link chain the run belongs to; absent when it shares no object with another run. */
  link_chain_id?: string;
  /** The agent's identity model, slug and name, also set for a run whose agent was deleted. */
  identity_mode?: AgentIdentityMode;
  agent_slug?: string;
  agent_name?: string;
}

/**
 * A Run as a list row. `created_by_name` is the starter's display name, from kora-agents or
 * resolved by the BFF from the identity service. It is null or absent when the principal is not
 * a tenant user (e.g. a webhook source).
 */
export interface RunWithAttribution extends Run {
  created_by_name?: string | null;
}

/** Top-level response from GET /agents/types. */
export interface AgentTypesListResponse {
  data: AgentType[];
}

/**
 * Agent-type 7-day token breakdown and spend.
 * Mirrors Go: inferencegw.AgentTypeUsage
 */
export interface AgentTypeUsage {
  /** Agent slug: the last segment of the agent SPIFFE principal the gateway attributes usage to. */
  agent_slug: string;
  prompt_tokens: number;
  completion_tokens: number;
  cache_read_tokens: number;
  cache_creation_tokens: number;
  total_tokens: number;
  estimated_cost_usd: number;
}

/** The reporting windows the agent insights routes accept. Mirrors Go: usagewindow.Period. */
export type AgentInsightsPeriod = '24h' | '7d' | '30d' | '90d';

/** One budget window of an agent. Mirrors Go: inferencegw.BudgetWindow. */
export interface AgentBudgetWindow {
  cadence: 'weekly' | 'monthly';
  limit_usd: number;
  /** Spend by agent in the window now. It can differ from the spend the limit check counts. */
  spend_usd: number;
  /** RFC 3339 time the window resets. */
  resets_at: string;
}

/** An agent's budget: a row per agent that has a window limit. Mirrors Go: inferencegw.AgentBudgetRow. */
export interface AgentBudgetStatus {
  agent_slug: string;
  per_run_limit_usd?: number;
  windows: AgentBudgetWindow[];
}

/**
 * Mirrors Go: inferencegw.AgentInsights plus what the BFF adds.
 * GET /api/agents/insights?period=24h|7d|30d|90d
 *
 * Agent traffic across the tenant, as aggregates per agent.
 */
export interface AgentInsightsResponse {
  period: AgentInsightsPeriod;
  usage: AgentTypeUsage[];
  total_cost_usd: number;
  /** Total for the window of the same length that ends where this one starts. */
  previous_total_usd: number;
  models: { model_id: string; estimated_cost_usd: number }[];
  /** Spend per bucket, oldest first, each with where it starts. */
  trend: { start: string; cost_usd: number }[];
  /** Absent when the policy bundle could not be read. */
  budgets?: AgentBudgetStatus[];
  /** Absent when kora-agents could not count runs. */
  outcomes?: { completed: number; failed: number };
}

/**
 * Mirrors Go: agents.RunStateCounts.
 * Every run the caller can see, counted by the state it is in now, whatever its age.
 */
export interface RunStateCounts {
  total: number;
  /** Absent states have no runs. */
  by_state: Partial<Record<RunState, number>>;
  /** Runs in flight: pending, starting, active or completing. */
  live: number;
  /** Live runs keyed by agent type id. */
  live_by_agent_type: Record<string, number>;
  /** How long the earliest-started live run has been running. */
  longest_live_ms: number;
}

/**
 * Mirrors Go: agents.RunStats.
 * The run counts and durations of one agent, or of every agent the caller can
 * read, for a window, from kora-agents.
 */
export interface AgentRunStats {
  /** Runs created in the window, and the part a trigger started; the rest are manual. */
  total: number;
  triggered: number;
  /** Runs that finished in the window. */
  completed: number;
  failed: number;
  /** Durations of the finished runs, in milliseconds. */
  durations: {
    median_ms: number;
    p95_ms: number;
    p99_ms: number;
    longest_ms: number;
    /** True when `buckets` cover 0 to p99 and slower runs are in `overflow`; false when they cover 0 to the longest run. */
    capped: boolean;
    /** Ten equal-width counts from 0 to p99 when capped, otherwise to the longest run. */
    buckets: number[];
    overflow: number;
  };
  current: RunStateCounts;
}

/**
 * Mirrors the GET /api/v1/runs response: one page of runs, newest first.
 * `next_cursor` is null on the last page.
 */
export interface RunsPage {
  runs: RunWithAttribution[];
  next_cursor: string | null;
}

/** A page of runs as the BFF run routes serve it. */
export interface RunsPageResponse {
  data: RunWithAttribution[];
  next_cursor: string | null;
}

/**
 * One `event: run` message of GET /api/v1/runs/stream, its SSE `id` the event spine seq.
 * `matches` says whether the run passes the stream's filters; `run` is the run's current list row.
 */
export interface RunStreamMessage {
  type: string;
  matches: boolean;
  run: RunWithAttribution;
}

// ── Graders — docs/adr/2026-11-19-graders.md ─────────────────────────────────

/** A run's or a question's verdict. */
export type GradeVerdict = 'pass' | 'fail' | 'uncertain';

/** A question's answer verdict. `skipped` means the question had no subject on the run. */
export type AnswerVerdict = GradeVerdict | 'skipped';

/** How grading ended for one run. `verdict` is set only when `graded`. */
export type GradeStatus = 'graded' | 'not_applicable' | 'applies_uncertain' | 'too_large' | 'error';

/** A Grader's standing against its `minPassRate` over its window of graded runs. */
export type GraderStatus = 'passing' | 'failing' | 'not_enough_runs' | 'no_minimum';

export type GraderQuestionType = 'boolean' | 'choice' | 'scale';

/** One question's answer on one run. Mirrors Go: agents.GradeAnswer. */
export interface GradeAnswer {
  question: string;
  type: GraderQuestionType;
  /** The question text. */
  text: string;
  /** The probability that the expected answer holds; null when skipped. */
  p: number | null;
  verdict: AnswerVerdict;
  /** A choice or scale answer's probability per option or level name. */
  probabilities?: Record<string, number>;
}

/** A run's grade on one Grader. Mirrors Go: agents.RunGrade. */
export interface RunGrade {
  grader: string;
  description: string;
  version: string;
  model: string;
  status: GradeStatus;
  verdict: GradeVerdict | null;
  applies_p: number | null;
  /** The tool_result cap in characters. 0 is no bodies. Null is not capped. */
  state_cap: number | null;
  input_tokens: number | null;
  model_served: string | null;
  /** Null when the model has no price. */
  cost_usd: number | null;
  graded_at: string;
  answers: GradeAnswer[];
}

/** GET /api/agents/runs/{runId}/chain: the run's link chain. Mirrors Go: agents.LinkChain. */
export interface RunLinkChainResponse {
  /** The chain's runs the caller may read, oldest first, the open run included. */
  runs: RunWithAttribution[];
  /** The label of the object the chain started from, such as "CON-355". Null when unknown. */
  linked_by: string | null;
}

/** GET /api/agents/runs/{runId}/grades */
export interface RunGradesResponse {
  grades: RunGrade[];
}

/** A Grader's standing over its current version's window of graded runs. Mirrors Go: agents.GraderSummary. */
export interface GraderSummary {
  name: string;
  description: string;
  /** A percent. Null means the Grader has no minimum. */
  min_pass_rate: number | null;
  version: string;
  status: GraderStatus;
  passed: number;
  graded: number;
  too_large: number;
}

/** GET /api/agents/types/{typeId}/graders */
export interface AgentGradersResponse {
  graders: GraderSummary[];
}

/** A pass/fail band. */
export interface GraderThreshold {
  pass: number;
  fail: number;
}

/** A choice option or a scale level. */
export interface GraderAnswerOption {
  name: string;
  description: string;
}

/** One answer a question can get, with how many of the window's runs had it as the most likely answer. Mirrors Go: agents.AnswerCount. */
export interface GraderAnswerCount {
  /** `yes` or `no` for a boolean; otherwise an option or level name. */
  name: string;
  /** Empty for a boolean's answers. */
  description: string;
  passes: boolean;
  skips: boolean;
  count: number;
}

/** A run whose answer to one question was fail or uncertain. */
export interface GraderFlaggedRun {
  run_id: string;
  /** The run's summary; null until one is written. */
  title: string | null;
  started_at: string;
  verdict: GradeVerdict;
}

/** One question of a Grader's version spec with its window counts. */
export interface GraderQuestion {
  name: string;
  type: GraderQuestionType;
  question: string;
  expect?: boolean;
  options?: GraderAnswerOption[];
  levels?: GraderAnswerOption[];
  accept?: string[];
  skip_on?: string[];
  threshold?: GraderThreshold;
  /** Every answer in spec order: yes and no, the options including none, or the levels lowest first. */
  answers: GraderAnswerCount[];
  failed: number;
  uncertain: number;
  /** The window's runs that failed or were uncertain on this question, newest first. */
  runs: GraderFlaggedRun[];
}

/**
 * GET /api/agents/types/{typeId}/graders/{name}. Questions come most failed and uncertain first.
 * Mirrors Go: agents.GraderDetail.
 */
export interface GraderDetail extends GraderSummary {
  model: string;
  threshold: GraderThreshold;
  applies_when?: string;
  questions: GraderQuestion[];
}

/**
 * GET /api/agents/types/overview/{slug}?period=24h|7d|30d|90d
 *
 * What the agent Overview reads for one window. A part the caller may not read
 * is absent; a part that failed is absent and named in `failed`.
 */
export interface AgentOverviewResponse {
  period: AgentInsightsPeriod;
  /** The gateway insights of this one agent. Absent without agents:usage:read. */
  insights?: AgentInsightsResponse;
  runStats?: AgentRunStats;
  /** Parts that errored or timed out, as opposed to refused with 403, which are only absent. */
  failed?: ('insights' | 'runStats')[];
}

/** Request body for POST /api/agents/types. */
export interface CreateAgentTypeRequest {
  name: string;
  slug: string;
  description?: string;
  system_prompt?: string;
  framework?: AgentFramework;
  /** Identity model. Omit for the default (autonomous). Immutable after creation. */
  identity_mode?: AgentIdentityMode;
  grant_scopes?: string[];
  connectivity?: Connectivity;
  connectors?: Connector[];
  /** Governed MCP tools the agent may call (mcp:<server>:<tool>:use). */
  mcp_tools?: string[];
  max_concurrent_runs?: number;
  /** Loop-guard thresholds; an absent field takes the platform default. */
  guardrails?: AgentTypeGuardrails;
  model_id?: string;
  /** Budget applied to the agent's policy grant. */
  budget?: AgentBudget;
  /** Environments to attach. One is the default. Omit for none (the kora base image). */
  environments?: AgentEnvironment[];
  /** Slugs of the skill bundles to assign. */
  bundles?: string[];
}

/** Request body for POST /api/agents/types/:typeId/runs. */
export interface StartRunRequest {
  task?: string;
}

/**
 * A saved agent-builder form. Not an agent type: it holds no grant, provisions
 * nothing, and is private to its creator. The payload is a partially-filled
 * CreateAgentTypeRequest with no invariants — the reader must tolerate
 * anything (docs/adr/2026-07-17-agent-builder.md §2). Mirrors Go:
 * agents.AgentTypeDraft.
 */
export interface AgentTypeDraft {
  id: string;
  tenant_id: string;
  created_by: string;
  payload: Partial<CreateAgentTypeRequest>;
  created_at: string;
  updated_at: string;
}

/**
 * Per-connector auto-egress entry — the hosts a connection's adapter implies.
 * Mirrors Go: agents.ConnectorEgress.
 */
export interface ConnectorEgress {
  connection: string;
  adapter: string;
  hosts: string[];
}

/** The hosts one attached environment contributes. Mirrors Go: agents.EnvironmentAccess. */
interface EnvironmentAccess {
  id: string;
  name: string;
  hosts: string[];
}

/**
 * The resolved, read-only view of what an agent type can actually reach, as
 * returned by GET /api/v1/agent-types/:id/effective-access. Folds together the
 * agent's own egress posture, its attached environments, and the auto-egress
 * implied by its connectors. Mirrors Go: agents.EffectiveAccess.
 */
export interface EffectiveAccess {
  /** true = open egress (reaches any host); `hosts` is empty in this case. */
  open: boolean;
  /** Hosts from the agent's own whitelist posture. */
  own_hosts: string[];
  /** What each attached environment contributes. */
  environments: EnvironmentAccess[];
  /** Union of every attached environment's hosts. */
  environment_hosts: string[];
  /** Per-connector auto-egress, grouped by connection. */
  connector_egress: ConnectorEgress[];
  /** Effective connectors (own + environment), with their granted actions. */
  connectors: Connector[];
  /** Deduplicated, sorted union of all reachable hosts (empty when open). */
  hosts: string[];
}

/**
 * Request body for POST /api/v1/agent-types/effective-access — the live-preview
 * endpoint. Resolves the effective-access view for a *draft* (unsaved)
 * connectivity config so the resolved panel can update as the user edits.
 * Mirrors Go: agents.EffectiveAccessPreviewRequest.
 */
export interface EffectiveAccessPreviewRequest {
  connectivity: Connectivity;
  connectors: Connector[];
  /** Environments to fold in. Omit or empty for none. */
  environments?: AgentEnvironment[];
}

/** Request body for PATCH /api/agents/types/:id. */
export interface UpdateAgentTypeRequest {
  name?: string;
  description?: string;
  framework?: AgentFramework;
  system_prompt?: string;
  max_concurrent_runs?: number;
  /** Loop-guard thresholds; an absent field takes the platform default. */
  guardrails?: AgentTypeGuardrails;
  model_id?: string;
  grant_scopes?: string[];
  /** Budget update: omit = unchanged; both limits zero = remove. */
  budget?: AgentBudget;
  connectivity?: Connectivity;
  connectors?: Connector[];
  /** Governed MCP tool grants; replaces the set. Omit = unchanged; [] clears. */
  mcp_tools?: string[];
  /** Replaces the attached environments. Omit leaves them unchanged. [] detaches all. */
  environments?: AgentEnvironment[];
  /** Replaces the assigned skill bundles. Omit leaves them unchanged. [] clears them. */
  bundles?: string[];
}

// ── Triggers ───────────────────────────────────────────────────────────────
//
// The Triggers feature starts agent runs automatically in response to external
// events. Three trigger kinds are supported: webhook, scheduled, and manual.
// Types mirror Go: internal/triggers.
// See docs/adr/2026-06-20-extended-trigger-types.md.

/**
 * A webhook source is a registered inbound origin of webhook deliveries, such as
 * an Alertmanager or a generic sender. A GitHub, Slack, Plane, GitLab or
 * Atlassian source comes from an Integration. Mirrors Go: triggers.WebhookSource.
 */
export interface WebhookSource {
  id: string;
  tenant_id: string;
  name: string;
  /** Source adapter id: alertmanager, generic, or github, slack, plane, gitlab and atlassian for an Integration's source. */
  provider: string;
  /** Read-only, set from the provider's adapter: `chat` for a chat platform, else `webhook`. */
  category?: SourceCategory;
  config?: Record<string, unknown>;
  enabled: boolean;
  created_at: string;
  updated_at: string;
  /**
   * Inbound requests that failed authentication. These never become
   * deliveries: a bad signature is an unauthenticated request, so recording
   * one as a row would let anyone on the internet grow the table. Surfaced
   * here so an admin with a wrong signing secret can still see it.
   */
  rejection_count?: number;
  last_rejection_at?: string;
  last_rejection_reason?: string;
  /** "crd" when the item is declared in the configuration repository and read-only here. */
  source?: ResourceSource;
  /** The repository that drives a declared item, if its resource names one. */
  repository?: string;
  /** The Integration that owns the source. Its signing secret comes from that Integration. */
  integration?: string;
}

/**
 * Response to source create/rotate. Mirrors Go: triggers.SourceResponse.
 * `secret` and `webhook_path` are returned ONCE (at create or secret rotation).
 */
export interface WebhookSourceResponse extends WebhookSource {
  /** Inbound path to configure on the provider; combine with the public base URL. */
  webhook_path: string;
  /** HMAC signing secret, shown once. Never returned on reads, nor when the provider issued it. */
  secret?: string;
}

/** Request body for POST /api/trigger-sources. */
export interface WebhookSourceCreateRequest {
  name: string;
  provider: string;
  config?: Record<string, unknown>;
  /** Write-only. A generic source with HMAC or Standard Webhooks may take a secret its sender issued. */
  signing_secret?: string;
}

/** Request body for PATCH /api/trigger-sources/:id. */
export interface WebhookSourceUpdateRequest {
  enabled?: boolean;
  rotate_secret?: boolean;
  /** Write-only. With `rotate_secret`, a secret the sender of a generic source issued. */
  signing_secret?: string;
  /** A generic source's attribution block. Replaces the stored one; `{}` removes it. */
  attribution?: Record<string, unknown>;
}

/** Trigger kind discriminant. */
export type TriggerKind = 'webhook' | 'scheduled' | 'manual' | 'event';

/** Cron schedule configuration for scheduled triggers. */
export interface ScheduleConfig {
  /** Standard 5-field cron expression (e.g. "0 9 * * 1-5"). */
  cron_expression: string;
  /** IANA timezone name (e.g. "Australia/Sydney"). */
  timezone: string;
  /**
   * Whether a fire missed while the platform was down runs on recovery.
   * Off by default: an agent doing real work twice is worse than not doing it,
   * and a long outage on a frequent schedule would dump a burst of runs.
   */
  catch_up?: boolean;
}

/** Field types a manual trigger may declare. */
export type InputFieldType = 'text' | 'number' | 'boolean' | 'choice';

/**
 * One input a manual trigger accepts. The same declaration renders the console
 * form and validates the API call, so the two cannot drift.
 */
export interface InputField {
  name: string;
  type: InputFieldType;
  label?: string;
  description?: string;
  required?: boolean;
  default?: string;
  /** Permitted values when type is "choice". */
  choices?: string[];
}

/** Input declaration for a manual trigger. */
export interface ManualConfig {
  inputs?: InputField[];
}

/** Overflow behavior when a trigger is at its concurrency ceiling. */
export type TriggerOverflow = 'wait' | 'replace' | 'refuse';

/** Upcoming fire returned by the schedule preview. */
export interface SchedulePreviewFire {
  at: string;
  label: string;
}

/** Response to POST /api/v1/triggers/schedule-preview. */
export interface SchedulePreviewResponse {
  next_fires: SchedulePreviewFire[];
  timezone: string;
}

/** What kind of source a provider's adapter makes. Mirrors Go: triggers.CategoryChat, CategoryWebhook. */
export type SourceCategory = 'chat' | 'webhook';

/**
 * Who may fire a webhook or chat command trigger. A sender passes when its id
 * or any of its roles is listed; both lists empty means anyone. The API
 * refuses any other key.
 */
export interface SenderRestriction {
  ids?: string[];
  roles?: string[];
}

/** A role a provider reports for a sender, with the text the console shows. Mirrors Go: triggers.SenderRole. */
export interface SenderRole {
  value: string;
  label: string;
  description: string;
}

/** What a sender restriction on a provider's triggers may name. Mirrors Go: triggers.Senders. */
export interface TriggerSenders {
  /** Empty when the provider reports no roles. */
  roles: SenderRole[];
}

/**
 * GET /trigger-sources/:id/event-types and GET /trigger-providers/:provider/event-types.
 * Declared types come from the provider's schema, observed ones from what a
 * source has sent; the provider endpoint has no observed types.
 */
export interface TriggerEventTypes {
  declared: string[];
  observed?: string[];
  category: SourceCategory;
  /** Present when the provider reports who caused an event, so a sender restriction applies. */
  senders?: TriggerSenders;
}

/** One field of a provider event, from its schema. Mirrors Go: triggers.Field. */
export interface TriggerField {
  /** Dotted path, e.g. `comment.body`, or `meta.event_type`. */
  path: string;
  group: string;
  description?: string;
  /** Allowed values, when the schema enumerates them. */
  enum?: string[];
  /** A family whose last segment is data, e.g. `commonLabels.<name>`. */
  pattern?: boolean;
}

/**
 * Burst coalescing for a webhook trigger. Fires that render the same `key`
 * within `window_seconds` start one run from the newest payload.
 */
export interface TriggerCoalesce {
  /** Template in the prompt_template syntax, at most 256 bytes. */
  key: string;
  /** 1..300. */
  window_seconds: number;
}

/** A trigger binds a firing condition to an agent. Mirrors Go: triggers.Trigger. */
export interface Trigger {
  id: string;
  tenant_id: string;
  /** "webhook" | "scheduled" | "manual" | "event" */
  kind: TriggerKind;
  /** Present for webhook triggers only. */
  source_id?: string;
  /** Set on a webhook trigger whose source was deleted. It does not fire and can only be disabled or deleted. */
  source_missing?: boolean;
  /** "crd" when the trigger is declared in the configuration repository and read-only here. */
  source?: ResourceSource;
  /** The repository that drives a declared item, if its resource names one. */
  repository?: string;
  name: string;
  agent_type_id: string;
  agent_slug: string;
  /** Present for webhook triggers only. */
  event_type?: string;
  /** field → allowed values; a delivery matches when every clause is satisfied. Webhook only. */
  match_condition?: Record<string, string[]>;
  /** field → substrings, matched ignoring case; omitted when unset. Webhook only. */
  match_contains?: Record<string, string[]>;
  prompt_template: string;
  /** Present for scheduled triggers only. */
  schedule_config?: ScheduleConfig;
  /** Present for manual triggers only: the inputs this trigger accepts. */
  manual_config?: ManualConfig;
  /** Webhook triggers only. */
  sender_restriction?: SenderRestriction;
  /** Webhook only, and only with overflow `wait`. Absent when off. */
  coalesce?: TriggerCoalesce;
  /**
   * What this trigger starts: "agent" for one agent, "routed" for a choice
   * among `routing.candidates` per delivery. A routed trigger has an empty
   * `agent_type_id` and `agent_slug`.
   */
  target_kind?: TriggerTargetKind;
  /** Webhook and event triggers only, set when `target_kind` is "routed". */
  routing?: TriggerRouting;
  /** Event triggers only: skip events about runs this trigger started or messaged. */
  ignore_own_runs?: boolean;
  enabled: boolean;
  created_at: string;
  updated_at: string;
  /** Whether the caller may fire this trigger. Set on reads. */
  can_fire?: boolean;

  /** Admission control: concurrency ceiling and what happens beyond it. */
  max_parallel?: number;
  overflow?: TriggerOverflow;
  max_queue_depth?: number;

  /** Delivery safety. Bounds the start request, which returns once the run is queued. Dispatch is abandoned after this window. */
  timeout_seconds?: number;
  dedupe_enabled?: boolean;
  autopause_enabled?: boolean;
  consecutive_failures?: number;
  /**
   * Set when the platform disabled this trigger itself after sustained
   * failure, which the console shows differently from one a person turned off.
   */
  auto_paused_at?: string;
  /** Deliveries admitted and queued for this trigger, not yet started. */
  pending_count?: number;
  /** Recent activity. Set on the list read only. */
  stats?: TriggerStats;
}

/** The windows `GET /api/v1/triggers?window=` counts stats over. Mirrors Go: triggers.StatsWindow. */
export type TriggerStatsWindow = '24h' | '7d';

/**
 * One trigger's activity over the window, counted by its own outcome for each
 * delivery that reached it. Mirrors Go: triggers.TriggerStats.
 */
export interface TriggerStats {
  /** Newest delivery this trigger attempted a run for, over all history; declined outcomes do not count. */
  last_fired_at: string | null;
  deliveries: number;
  /** Dispatched or joined. */
  started: number;
  /** Failed, denied or dropped. */
  failed: number;
  /**
   * Counts by the trigger status `status=` filters a trigger's deliveries on: started, failed,
   * filtered, skipped, superseded, missed, verified. They sum to `deliveries`.
   */
  status_counts: Record<string, number>;
  /**
   * Buckets aligned to UTC, oldest first, from the one holding the window's start to the one
   * holding now: thirteen of two hours for 24h, fifteen of twelve hours for 7d.
   */
  buckets: TriggerStatsBucket[];
}

/** Mirrors Go: triggers.StatsBucket. */
export interface TriggerStatsBucket {
  start: string;
  started: number;
  failed: number;
  other: number;
}

/** The tenant's trigger activity over the window. Mirrors Go: triggers.TenantTriggerStats. */
export interface TenantTriggerStats {
  deliveries: number;
  started: number;
  failed: number;
  /** Delivery arrival to run start, over started outcomes; null when nothing started. */
  dispatch_p50_ms: number | null;
  dispatch_p95_ms: number | null;
}

/** What a trigger starts. Mirrors Go: triggers.TargetKindAgent, TargetKindRouted. */
export type TriggerTargetKind = 'agent' | 'routed';

/** How sure the decision model must be before a delivery is routed. */
export type TriggerRoutingConfidence = 'strict' | 'balanced' | 'loose';

/** A routed trigger's routing object. Mirrors Go: triggers.RoutingConfig. */
export interface TriggerRouting {
  /** Agent type ids a delivery may start or join, 2..20. */
  candidates: string[];
  /** The decision model's catalog id, e.g. "liquid/d1". */
  model: string;
  confidence: TriggerRoutingConfidence;
  /** The candidate that takes a delivery routing is unsure about; null starts no run. */
  fallback_agent_type_id: string | null;
  /** Lets a delivery join an open run. Omitted on a request, it is on. */
  join_runs?: boolean;
  /** Template in the prompt_template syntax; a match joins that key's open run. */
  join_key?: string;
}

/**
 * An agent type as the routing step lists it. Mirrors Go:
 * triggers.RoutingCandidate, from GET /api/v1/triggers/routing/candidates.
 */
export interface TriggerRoutingCandidate {
  id: string;
  slug: string;
  name: string;
  description: string;
  identity_mode?: AgentIdentityMode;
  /** The caller holds the agent's run scopes and the agent is not delegated. */
  runnable: boolean;
  /** Why a non-runnable agent cannot be a candidate. */
  reason?: string;
}

/** Outcomes of a routing decision. Mirrors Go: triggers.RouteOutcome*. */
export type TriggerRouteOutcome = 'new_run' | 'joined_run' | 'fallback_run' | 'no_run';

/**
 * What a routed trigger decided for one delivery, on its delivery run row.
 * Mirrors Go: triggers.RoutingDecision.
 */
export interface TriggerRoutingDecision {
  outcome: TriggerRouteOutcome;
  key_matched: boolean;
  join_key: string | null;
  /** Null when the join key decided without a model call. */
  model: string | null;
  /** The agent that received the delivery. */
  agent_type_id: string | null;
  /** The chosen option's probability. */
  probability: number | null;
  threshold: number | null;
  /** Probabilities keyed by agent type id, and by run id ("new" for a new run). */
  scores: { agents?: Record<string, number>; runs?: Record<string, number> };
  /** below_threshold, decision_failed or run_closed. */
  fallback_reason: string | null;
  error: string | null;
}

/** Request body for POST /api/triggers. */
export interface TriggerCreateRequest {
  /**
   * Trigger kind. Defaults to "webhook" when omitted for backward compatibility.
   */
  kind?: TriggerKind;
  /** Required for webhook triggers. */
  source_id?: string;
  name: string;
  /** Required unless `target_kind` is "routed". */
  agent_type_id?: string;
  /** Defaults to "agent". "routed" is for webhook and event triggers and needs `routing`. */
  target_kind?: TriggerTargetKind;
  routing?: TriggerRouting;
  /**
   * Ignored by the backend, which resolves the canonical slug from
   * `agent_type_id` server-side. Optional and retained only for backward
   * compatibility — do not rely on it being honored.
   */
  agent_slug?: string;
  /** Required for webhook triggers. */
  event_type?: string;
  match_condition?: Record<string, string[]>;
  match_contains?: Record<string, string[]>;
  prompt_template: string;
  /** Required for scheduled triggers. */
  schedule_config?: ScheduleConfig;
  /** For manual triggers: the inputs the console form and the API validate. */
  manual_config?: ManualConfig;
  /** Webhook only. */
  sender_restriction?: SenderRestriction;
  /** Webhook only, and only with overflow `wait`. Both fields are required together. */
  coalesce?: TriggerCoalesce;
  /** Event triggers only. Omitted, it is on. */
  ignore_own_runs?: boolean;
  // ── Admission control (all optional; defaults per kind when omitted) ──
  /** Concurrency ceiling, 1..16. */
  max_parallel?: number;
  /** What happens to an arrival beyond the ceiling. */
  overflow?: 'wait' | 'replace' | 'refuse';
  /** Queue bound when overflow is 'wait', 1..500. */
  max_queue_depth?: number;
  /** How long a queued delivery may wait before it is dropped, 5..600 seconds. */
  timeout_seconds?: number;
  dedupe_enabled?: boolean;
  autopause_enabled?: boolean;
}

/** Request body for PATCH /api/triggers/:id. */
export interface TriggerUpdateRequest {
  name?: string;
  event_type?: string;
  match_condition?: Record<string, string[]>;
  /** Replaces the contains filters when present; `{}` removes them. */
  match_contains?: Record<string, string[]>;
  prompt_template?: string;
  enabled?: boolean;
  /** For scheduled triggers: update the cron schedule. */
  schedule_config?: ScheduleConfig;
  /** Webhook only. Replaces the restriction; both lists empty removes it. */
  sender_restriction?: SenderRestriction;
  /** Webhook only. Replaces the setting; `{}` removes it; omit to leave it alone. */
  coalesce?: TriggerCoalesce | Record<string, never>;
  /** Routed triggers only. Replaces the stored routing object. */
  routing?: TriggerRouting;
  /** Event triggers only. */
  ignore_own_runs?: boolean;
  /**
   * Suppress a repeat of a delivery already seen. Omit to leave unchanged: a
   * PATCH that only renames a trigger must not re-arm its safety settings.
   */
  dedupe_enabled?: boolean;
  /** Disable the trigger automatically after repeated consecutive failures. */
  autopause_enabled?: boolean;
  // ── Admission tuning (same bounds as create; applies to the next delivery) ──
  max_parallel?: number;
  overflow?: 'wait' | 'replace' | 'refuse';
  max_queue_depth?: number;
  timeout_seconds?: number;
}

/** Request body for POST /api/triggers/:id/fire (manual triggers only). */
export interface TriggerFireRequest {
  /** Values substituted into {{ var.key }} placeholders in the prompt template. */
  variables?: Record<string, string>;
}

/** Response from POST /api/triggers/:id/fire. */
export interface TriggerFireResponse {
  delivery_id: string;
  run_id: string;
}

/** GET /api/v1/triggers: the triggers with their stats, and the tenant's stats. */
export interface TriggerList {
  triggers: Trigger[];
  /** Null when the API answered without tenant stats. */
  stats: TenantTriggerStats | null;
}

/** One page of deliveries, newest first. `next_cursor` is null on the last page. */
export interface TriggerDeliveryPage {
  deliveries: TriggerDelivery[];
  next_cursor: string | null;
}

/** A durable record of a trigger delivery and its outcome. Mirrors Go: triggers.Delivery. */
export interface TriggerDelivery {
  id: string;
  tenant_id: string;
  /** "webhook" | "scheduled" | "manual" | "event" */
  kind: TriggerKind;
  /** Present for webhook deliveries. */
  source_id?: string;
  /** The matched trigger (all kinds). */
  trigger_id?: string;
  /** Denormalised name of the matched trigger, so a feed can name it without a lookup. */
  trigger_name?: string;
  provider_delivery_id?: string;
  event_type?: string;
  /** The platform event an event delivery fired on. */
  event_id?: string;
  /**
   * What happened to the arrival itself. Derived from the per-trigger outcomes
   * in `runs` once the fan-out completes, never authored independently.
   *
   * verified | dispatched | skipped | failed | duplicate | missed.
   *
   * Deliberately absent: failed authentication. A bad signature is an
   * unauthenticated request, counted on the source rather than recorded here,
   * so every delivery is an arrival that authenticated.
   */
  status: string;
  run_id?: string;
  error?: string;
  payload_excerpt?: string;
  /** Full captured body, nulled once past the tenant's retention window. */
  payload?: string;
  payload_bytes?: number;
  payload_purged?: boolean;
  /** Why a non-dispatch arrival ended as it did (duplicate, missed). */
  reason?: string;
  /** The delivery this one re-runs; a redelivery references, never edits. */
  redelivery_of?: string;
  /** Principal ID of the caller who fired a manual trigger. */
  fired_by?: string;
  /** Cron tick time for scheduled trigger deliveries. */
  scheduled_at?: string;
  /** Who caused a delivery of an Integration's source. Absent for every other delivery. */
  sender?: TriggerDeliverySender;
  received_at: string;
  /** One entry per matched trigger — the complete per-trigger dispatch record. */
  runs?: TriggerDeliveryRun[];
  /** One entry per coalescing trigger this delivery matched. */
  coalesce_keys?: TriggerDeliveryCoalesceKey[];
}

/**
 * Who caused a delivery, as the outside system names them, and the person they were matched to.
 * Mirrors Go: triggers.DeliverySender.
 */
export interface TriggerDeliverySender {
  /** The account's id in the outside system. Never shown. */
  external_id: string;
  /** The account's name in the outside system. */
  name?: string;
  /** Set when `match` is link or email. */
  user_id?: string;
  /** The matched person's display name. */
  user_name?: string;
  /** Empty when no trigger matched the delivery and the sender was not looked up. */
  match?: 'link' | 'email' | 'none' | '';
}

/** The coalescing key one trigger rendered for a delivery. */
export interface TriggerDeliveryCoalesceKey {
  trigger_id: string;
  /** Absent when `key_too_long` is set. */
  key?: string;
  /** The rendered key exceeded 256 bytes, so this fire did not coalesce. */
  key_too_long?: boolean;
}

/** A single matched-trigger dispatch within a delivery. */
export interface TriggerDeliveryRun {
  id: string;
  delivery_id: string;
  trigger_id: string;
  /** Denormalised name of this entry's trigger. */
  trigger_name?: string;
  /** Present when the run started; absent when the dispatch failed. */
  run_id?: string;
  /**
   * What happened for this trigger:
   * dispatched | joined | unrouted | failed | filtered | denied | superseded |
   * dropped | paused | cancelled. `cancelled` means the trigger was deleted while
   * the fire waited; it counts as skipped, not failed. `joined` sent the delivery to a run already working;
   * `unrouted` started nothing under a routed trigger's no-run fallback.
   *
   * This is the level admission control, auto-pause and the console's
   * per-trigger badges act on.
   */
  status: string;
  error?: string;
  /** Id of the delivery whose fire replaced this one; set when `status` is `superseded`. */
  superseded_by?: string;
  /** The decision a routed trigger made for this delivery. */
  routing?: TriggerRoutingDecision;
  created_at: string;
}

/**
 * An agent type's loop-guard thresholds (docs/adr/2026-09-29-agent-run-guardrails.md).
 * Each warn is at least 1 and each pause is greater than its warn.
 */
export interface AgentTypeGuardrails {
  repeated_call_warn?: number;
  repeated_call_pause?: number;
  wait_rearm_warn?: number;
  wait_rearm_pause?: number;
}

// ── Skills ──────────────────────────────────────────────────────────────
// Mirrors the skills-service JSON (backend/internal/skills): GET /v1/marketplaces, /v1/marketplaces/skills,
// /v1/marketplaces/{slug}/skills/{path} and its ?file= form.

/** Whether a Marketplace's content is the organisation's own or third-party, not repository visibility. */
export type MarketplaceOrigin = 'internal' | 'external';

export interface Marketplace {
  /** The SkillMarketplace resource name. */
  slug: string;
  origin: MarketplaceOrigin;
  /** The repository name. Not unique across owners. */
  name: string;
  /** `owner/repo`. */
  repository: string;
  /** The ref the resource names, or `""` for the default branch. */
  ref: string;
  /** Null until the Marketplace's list has been read into the cache, as are syncedAt and skillCount. */
  commit: string | null;
  syncedAt: string | null;
  skillCount: number | null;
}

export interface MarketplaceList {
  marketplaces: Marketplace[];
}

export interface SkillSummary {
  /** The Marketplace slug. With `path`, the skill's identity. */
  marketplace: string;
  /** The skill's folder path in the repository. */
  path: string;
  name: string;
  /** The first `# ` heading of SKILL.md, or `name`. */
  title: string;
  description: string;
  version: string | null;
  tags: string[];
  tools: string[];
  /** `disable-model-invocation: true`: only a user can start the skill. */
  manualOnly: boolean;
}

/** GET /v1/marketplaces/skills: one page across the tenant's Marketplaces, one Marketplace or a set of keys. */
export interface SkillsPage {
  skills: SkillSummary[];
  total: number;
  offset: number;
  limit: number;
  /** Marketplaces left out of an all-Marketplaces page because they could not be read. */
  failures?: { marketplace: string; message: string }[];
}

/** A supporting file in a skill folder, listed without its content. */
export interface SkillFileEntry {
  /** Relative to the skill folder. */
  path: string;
  /** Bytes. */
  size: number;
}

export interface Skill {
  marketplace: string;
  path: string;
  name: string;
  title: string;
  description: string;
  origin: MarketplaceOrigin;
  repository: string;
  ref: string;
  commit: string;
  /** The same frontmatter values as the skill's list item. */
  version: string | null;
  tags: string[];
  tools: string[];
  manualOnly: boolean;
  /** The full SKILL.md, frontmatter included. */
  content: string;
  /** The other text files, in path order. */
  files: SkillFileEntry[];
}

/** GET /v1/marketplaces/{slug}/skills/{path}?file={path}: one supporting file. */
export interface SkillFile {
  path: string;
  content: string;
}

/** What a run started with: its bundles, and each distinct skill with its commit or why it was not delivered. */
export interface RunSkills {
  /** A bundle's name is empty when the skills could not be loaded at all. */
  bundles: { slug: string; name?: string; skills: BundleSkillRef[] }[];
  skills: {
    marketplace: string;
    path: string;
    name?: string;
    commit?: string;
    bundles: string[];
    /** The SHA-256 of the skill's manifest, for a delivered skill. */
    digest?: string;
    /** Set for a skill not delivered, such as `marketplace_unavailable` or `duplicate_name`. */
    error?: string;
  }[];
  /** `skills_unavailable` when the run's skills could not be loaded; it then started with none. */
  error?: string;
}

/** A skill in a bundle, by its Marketplace slug and folder path. */
export interface BundleSkillRef {
  marketplace: string;
  path: string;
}

/**
 * A skill of a bundle as GET /v1/bundles returns it. `skill` is null and `commit` empty while the
 * skill's Marketplace cannot be read. A skill the Marketplace no longer serves is left out.
 */
export interface BundleSkill extends BundleSkillRef {
  skill: SkillSummary | null;
  /** The Marketplace's `owner/repo`. */
  repository: string;
  ref: string;
  /** The commit a run would get now. */
  commit: string;
}

/** GET /v1/bundles/{slug}. A `crd` bundle is declared in git and refuses API writes. */
export interface SkillBundle {
  id: string;
  slug: string;
  name: string;
  description: string;
  skills: BundleSkill[];
  source: ResourceSource;
  repository?: string;
  createdAt: string;
  updatedAt: string;
}

/**
 * GET /v1/bundles, in slug order. The API's `failures` are left out: a skill whose Marketplace
 * cannot be read says so on its own row.
 */
export interface SkillBundleList {
  bundles: SkillBundle[];
}

/** POST /v1/bundles. */
export interface CreateBundleRequest {
  slug: string;
  name: string;
  description: string;
  skills: BundleSkillRef[];
}

/** PATCH /v1/bundles/{slug}. A missing field is left unchanged; `skills` replaces the list. */
export interface UpdateBundleRequest {
  name?: string;
  description?: string;
  skills?: BundleSkillRef[];
  /** Membership changes apply to the stored list, including any refs omitted from reads. */
  add_skills?: BundleSkillRef[];
  remove_skills?: BundleSkillRef[];
}

// ---------------------------------------------------------------------------
// Events domain  (kora-events, docs/adr/2026-11-06-event-spine.md)
// ---------------------------------------------------------------------------

export type EventPrincipalType = 'USER' | 'AGENT' | 'TRIGGER' | 'SYSTEM';

/** One CloudEvents 1.0 event with the kora extension attributes. */
export interface KoraEvent {
  specversion: string;
  id: string;
  source: string;
  type: string;
  subject: string;
  time: string;
  datacontenttype: string;
  koratenant: string;
  koraprincipal: string;
  koraprincipaltype: EventPrincipalType;
  /** The principal's display name at publish time; empty when the claims had none. */
  koraprincipalname?: string;
  koradelegator?: string;
  korarun?: string;
  koraagent?: string;
  koracausedby?: string;
  korachaindepth: number;
  koratriggers?: string[];
  traceparent?: string;
  data: {
    entity: Record<string, unknown>;
    changed?: string[];
    entity_version?: number;
    occurred_at: string;
  };
}

/** One event in the log, as `GET /v1/events` and the stream return it. */
export interface EventRecord {
  seq: number;
  recorded_at: string;
  event: KoraEvent;
}

/** GET /v1/events: a page of events, newest first. */
export interface EventPage {
  events: EventRecord[];
  next_cursor: string | null;
}

// ---------------------------------------------------------------------------
// Integrations domain  (kora-agents read API, identity account links)
// ---------------------------------------------------------------------------

export type IntegrationProvider = 'github' | 'slack' | 'plane' | 'gitlab' | 'atlassian';

/** Something an admin must act on. An integration that works has none. */
export interface IntegrationFault {
  kind: 'needs_setup' | 'invalid_manifest' | 'out_of_sync' | 'failing';
  /** A few words for a table cell. */
  reason: string;
  /** One sentence that states the resource and the cause. */
  message: string;
}

/** One integration as `GET /api/v1/integrations` and `GET /api/v1/integrations/{name}` return it. */
export interface Integration {
  name: string;
  provider: IntegrationProvider;
  /** The outside account's label, such as a GitHub organization or a Slack workspace. */
  display_name: string;
  repository: string;
  /** The projected child names. A child the integration does not project is an empty string. */
  trigger_source: string;
  connection: string;
  mcp_server: string;
  webhook_path: string;
  account_linking: { enabled: boolean; email_matching: boolean };
  triggers: number;
  agents: number;
  fault?: IntegrationFault;
}

/** GET /api/v1/integrations */
export interface IntegrationsResponse {
  integrations: Integration[];
}

/** GET /api/v1/identity/integration-link-counts: tenant members, and linked people per integration. */
export interface IntegrationLinkCounts {
  members: number;
  linked: Record<string, number>;
}

/** A tenant member with their link state for one integration. */
export interface IntegrationMember {
  id: string;
  email: string;
  display_name: string;
  /** Their name in the outside system, when linked or matched. */
  external_display_name?: string;
  /** `link`: they signed in to the outside system. `email`: matched by a verified email. */
  method: 'link' | 'email' | null;
  linked_at?: string;
}

/** GET /api/v1/identity/integrations/{integration}/members */
export interface IntegrationMembersResponse {
  members: IntegrationMember[];
  total: number;
  linked: number;
  page: number;
  limit: number;
}

/** `linked`: the person signed in to the outside system. `email`: matched by a verified email. */
export type IntegrationLinkState = 'linked' | 'email' | 'none';

/** The caller's link state for one integration, as `GET /api/v1/identity/integration-links` returns it. */
export interface IntegrationLink {
  integration: string;
  provider: IntegrationProvider;
  /** The outside account's label. */
  display_name: string;
  state: IntegrationLinkState;
  /** The person's name in the outside system, when linked or matched. */
  external_display_name?: string;
  linked_at?: string;
}

/** GET /api/v1/identity/integration-links */
export interface IntegrationLinksResponse {
  links: IntegrationLink[];
}

/** POST /api/v1/identity/integration-links/{integration}/start */
export interface StartIntegrationLinkResponse {
  authorize_url: string;
}

/** POST /api/v1/identity/integration-links/callback: the new link, and the console path to return to. */
export interface IntegrationLinkCallbackResponse extends IntegrationLink {
  return_to: string;
}

// ---------------------------------------------------------------------------
// Tenant limits domain  (kora-agents GET /api/v1/tenant/usage)
// ---------------------------------------------------------------------------

/** The use of one count limit, as the KoraTenant status holds it. */
export interface TenantLimitUsageRaw {
  used: number;
  limit: number;
  /** The highest of 0, 50, 80 and 100 that `used` has reached of `limit`. */
  level: number;
  /** ISO 8601 time kora-agents last wrote the entry. */
  updatedAt: string;
}

/** The size cap of one sandbox. A dimension the tenant does not cap is absent. */
export interface TenantSandboxSizeCapRaw {
  cpu?: string;
  memory?: string;
  disk?: string;
}

/**
 * The limits that have a configured value and no usage: the request rate and the sandbox size
 * cap. A limit the tenant does not set is absent.
 */
export interface TenantConfiguredLimitsRaw {
  requestsPerMinute?: number;
  sandboxSize?: TenantSandboxSizeCapRaw;
}

/**
 * GET /api/v1/tenant/usage. The usage map is empty when the tenant sets no limit that kora
 * counts, and `configured` is empty when it sets neither the request rate nor the size cap.
 */
export interface TenantUsageResponse {
  usage: Record<string, TenantLimitUsageRaw>;
  configured: TenantConfiguredLimitsRaw;
}
