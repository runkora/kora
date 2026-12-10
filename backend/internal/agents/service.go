package agents

import (
	"context"

	"go.opentelemetry.io/otel"

	"github.com/runkora/kora/backend/internal/platform/clients/sessionmanager"
)

// agentsTracer is the package-level OpenTelemetry tracer used by both services.
var agentsTracer = otel.Tracer("github.com/runkora/kora/backend/internal/agents")

// k8sProvisioner abstracts K8sProvisioner so it can be replaced in tests.
type k8sProvisioner interface {
	ProvisionAgentType(ctx context.Context, at AgentType, namespace string) error
	DeprovisionAgentType(ctx context.Context, at AgentType, namespace string) error
	EnsureAgentGrant(ctx context.Context, at AgentType, namespace string) error
	GetAgentBudget(ctx context.Context, at AgentType, namespace string) (*AgentBudget, error)
	// AgentPods returns the agent's bound pods that are not terminating, oldest first, with each Ready pod's IP.
	AgentPods(ctx context.Context, at AgentType, namespace string) (agentPods, error)
	// LiveAgentPods reads the agent's bound pods from the API server. BindPod binds a pool pod to the agent and
	// returns its name, labeled busy when busy is set (docs/adr/2026-11-22-agent-cold-tier.md, D5).
	LiveAgentPods(ctx context.Context, at AgentType, namespace string) (agentPods, error)
	BindPod(ctx context.Context, at AgentType, namespace string, busy bool) (string, error)
	// PodIP returns the IP of the bound pod name, Ready or draining.
	PodIP(ctx context.Context, namespace, name string) (string, error)
	// MarkPodBusy reads from the API server whether the pod name exists and is not terminating, and labels a
	// live pod busy.
	MarkPodBusy(ctx context.Context, namespace, name string) (bool, error)
	ProvisionSandbox(ctx context.Context, run Run, agentTypeSlug, namespace string, spec SandboxSpec) (Sandbox, error)
	LookupSandbox(ctx context.Context, runID, namespace string) (Sandbox, bool, error)
	SandboxEnvironment(ctx context.Context, runID, namespace string) (envID string, live bool, err error)
	// DeleteSandbox reports whether there was a pod to delete.
	DeleteSandbox(ctx context.Context, runID, namespace string) (bool, error)
}

// smClient abstracts sessionmanager.Client so it can be replaced in tests.
type smClient interface {
	CreateSession(ctx context.Context, pod sessionmanager.Pod, req sessionmanager.CreateSessionRequest) (sessionmanager.CreateSessionResponse, error)
	// idleTimeoutSecs, when above zero, replaces the session's idle timeout from this message on.
	SendMessage(ctx context.Context, pod sessionmanager.Pod, runID, content string, idleTimeoutSecs int, fromPerson bool, from *sessionmanager.From) error
	InterruptSession(ctx context.Context, pod sessionmanager.Pod, runID string) error
	CloseSession(ctx context.Context, pod sessionmanager.Pod, runID string) error
	Memory(ctx context.Context, pod sessionmanager.Pod) (sessionmanager.Memory, error)
	// Bound reports whether the pod serves its agent's identity and holds the agent token.
	Bound(ctx context.Context, pod sessionmanager.Pod) (bool, error)
}

// ── Request types ─────────────────────────────────────────────────────────────

type CreateAgentTypeRequest struct {
	TenantID     string         `json:"tenant_id"`
	Name         string         `json:"name"`
	Slug         string         `json:"slug"`
	Description  string         `json:"description"`
	SystemPrompt string         `json:"system_prompt"`
	Framework    AgentFramework `json:"framework"`
	// IdentityMode selects the agent's identity model: autonomous (default) or
	// delegated. Immutable after creation — see docs/adr/2026-07-23-delegated-agent-identity.md.
	IdentityMode IdentityMode  `json:"identity_mode"`
	GrantScopes  []string      `json:"grant_scopes"`
	Connectivity *Connectivity `json:"connectivity"`
	Connectors   []Connector   `json:"connectors"`
	// MCPTools are the governed MCP tools this agent may call (mcp:<server>:<tool>:use).
	MCPTools []string `json:"mcp_tools"`
	// Environments attaches environments. One is the default. Omitted means the
	// built-in default environment.
	Environments      []AgentEnvironment `json:"environments"`
	MaxConcurrentRuns int                `json:"max_concurrent_runs"`
	// IdleTimeoutSecs is the agent's idle timeout for runs a person or another agent starts, 1 to 86400. Zero leaves it to the install.
	IdleTimeoutSecs int     `json:"idle_timeout_secs"`
	ModelID         *string `json:"model_id"`
	// Guardrails sets loop-guard thresholds; omitted fields take the defaults.
	Guardrails *Guardrails `json:"guardrails"`
	// Budget is applied to the agent's policy grant (nil = no budget).
	Budget *AgentBudget `json:"budget"`
	// Bundles assigns skill bundles by slug. Each must be a bundle of the tenant.
	Bundles []string `json:"bundles"`
}

type UpdateAgentTypeRequest struct {
	ID                string          `json:"-"`
	Name              *string         `json:"name"`
	Description       *string         `json:"description"`
	SystemPrompt      *string         `json:"system_prompt"`
	Framework         *AgentFramework `json:"framework"`
	MaxConcurrentRuns *int            `json:"max_concurrent_runs"`
	// IdleTimeoutSecs replaces the agent's idle timeout. nil = unchanged; zero clears it.
	IdleTimeoutSecs *int    `json:"idle_timeout_secs"`
	ModelID         *string `json:"model_id"`
	// Guardrails replaces the loop-guard thresholds. nil = unchanged; an empty
	// object restores every default.
	Guardrails  *Guardrails `json:"guardrails"`
	GrantScopes []string    `json:"grant_scopes"`
	// Budget updates the agent's grant budget. nil = unchanged; both limits
	// zero = remove the budget.
	Budget       *AgentBudget  `json:"budget"`
	Connectivity *Connectivity `json:"connectivity"`
	Connectors   []Connector   `json:"connectors"`
	// MCPTools replaces the governed MCP tool grants. nil = unchanged; an empty
	// slice clears all MCP tool access.
	MCPTools []string `json:"mcp_tools"`
	// Environments replaces the attached environments. nil leaves them unchanged.
	// An empty list leaves the built-in default.
	Environments *[]AgentEnvironment `json:"environments"`
	// Bundles replaces the assigned skill bundles. nil leaves them unchanged and
	// an empty list clears them.
	Bundles *[]string `json:"bundles"`
	// IdentityMode is accepted only to be validated: the identity model is
	// immutable after creation, so any value other than the current one is
	// rejected with ErrIdentityModeImmutable. nil/empty = untouched.
	IdentityMode *IdentityMode `json:"identity_mode"`
}

type StartRunRequest struct {
	TenantID       string `json:"tenant_id"`
	AgentTypeID    string `json:"agent_type_id"`
	InitialMessage string `json:"initial_message"`
	// CreatedBy is intentionally absent: the run creator is always derived from the
	// verified platform token in ctx, never from the request body.

	// TriggerID, TriggerName, TriggerKind and DeliveryID attribute the run to
	// the trigger that started it. Only a SERVICE principal may set them — see
	// authorizeTriggerAttribution — because a run claiming a trigger started it
	// is an audit record, and an audit record a human caller can author about
	// itself is worth nothing.
	//
	// Unlike created_by these cannot be derived from the token: the token names
	// the trigger's principal, not which of its deliveries is being dispatched,
	// and kora-agents does not read the triggers database.
	TriggerID   string `json:"trigger_id,omitempty"`
	TriggerName string `json:"trigger_name,omitempty"`
	TriggerKind string `json:"trigger_kind,omitempty"`
	DeliveryID  string `json:"delivery_id,omitempty"`
	// TriggerIdleTimeoutSecs is how long the trigger lets the run stay idle. Zero leaves it to the install's
	// agents.idleTimeout.triggerSecs. Only a trigger may set it, and only with a trigger_id.
	TriggerIdleTimeoutSecs int `json:"trigger_idle_timeout_secs,omitempty"`

	// CausedBy is the event that led a trigger to send this, and ChainDepth that
	// event's depth plus one. Only a trigger may set them (docs/adr/2026-11-06-event-spine.md, section 7).
	CausedBy   string `json:"caused_by,omitempty"`
	ChainDepth int    `json:"chain_depth,omitempty"`

	// LinkRunID is the run that emitted the event behind CausedBy. Only a trigger
	// that sets CausedBy may set it, and the run joins its link chain (docs/adr/2026-12-07-run-linking.md).
	LinkRunID string `json:"link_run_id,omitempty"`
	// LinkRunAgent, when set, is the agent LinkRunID must belong to, or the run joins no chain.
	LinkRunAgent string `json:"link_run_agent,omitempty"`
	// Sources link to what started the run. Only a SERVICE principal may set them.
	Sources []RunSource `json:"sources,omitempty"`
	// References cite other objects in the delivery's text. Only a SERVICE principal may set them.
	References []RunReference `json:"references,omitempty"`
	// Event summarizes the event behind the first message. Only a SERVICE principal may set it.
	Event *RunEventSummary `json:"event,omitempty"`
	// Sender is who caused the delivery that starts the run. Only a trigger
	// principal may set it, with the trigger it names.
	Sender *RunSender `json:"sender,omitempty"`
}

// SendMessageRequest is the body of POST /api/v1/runs/{id}/messages.
type SendMessageRequest struct {
	Content string `json:"content"`
	// TriggerID, TriggerName and DeliveryID name the trigger and delivery that
	// sent the message. Only a SERVICE principal may set them, under the same
	// check as a run start's attribution.
	TriggerID   string `json:"trigger_id,omitempty"`
	TriggerName string `json:"trigger_name,omitempty"`
	DeliveryID  string `json:"delivery_id,omitempty"`

	// CausedBy is the event that led a trigger to send this, and ChainDepth that
	// event's depth plus one. Only a trigger may set them (docs/adr/2026-11-06-event-spine.md, section 7).
	CausedBy   string `json:"caused_by,omitempty"`
	ChainDepth int    `json:"chain_depth,omitempty"`

	// LinkRunID is the run that emitted the event behind CausedBy. Only a trigger
	// that sets CausedBy may set it, and the run joins its link chain.
	LinkRunID string `json:"link_run_id,omitempty"`
	// LinkRunAgent, when set, is the agent LinkRunID must belong to, or the run joins no chain.
	LinkRunAgent string `json:"link_run_agent,omitempty"`
	// Sources link to what sent the message and are appended to the run's
	// sources. Only a SERVICE principal may set them.
	Sources []RunSource `json:"sources,omitempty"`
	// References cite other objects in the delivery's text. Only a SERVICE principal may set them.
	References []RunReference `json:"references,omitempty"`
	// Event summarizes the event behind the message. Only a SERVICE principal may set it.
	Event *RunEventSummary `json:"event,omitempty"`
	// Sender is who caused the delivery that sent the message. Only a trigger
	// principal with an accepted trigger_id may set it, and it grants nothing.
	Sender *RunSender `json:"sender,omitempty"`
}

// EffectiveAccessPreviewRequest is a draft connectivity config resolved without
// persisting — backs the live "Effective access" preview as the user edits.
type EffectiveAccessPreviewRequest struct {
	Connectivity Connectivity       `json:"connectivity"`
	Connectors   []Connector        `json:"connectors"`
	Environments []AgentEnvironment `json:"environments"`
}
