package agents

import (
	"encoding/json"
	"slices"

	"github.com/runkora/kora/backend/internal/platform/events"
)

// The event spine payloads of kora-agents (docs/adr/2026-11-06-event-spine.md,
// section 14). Each is built field by field from its row, so a new column reaches an event only when it is added here.

// agentFields are the agent's settings an update compares. An update lists each changed field,
// the ones its entity leaves out included.
type agentFields struct {
	events.AgentPayload
	Description       string         `json:"description"`
	SystemPrompt      string         `json:"system_prompt"`
	Framework         AgentFramework `json:"framework"`
	GrantScopes       []string       `json:"grant_scopes"`
	Connectivity      Connectivity   `json:"connectivity"`
	Connectors        []Connector    `json:"connectors"`
	MCPTools          []string       `json:"mcp_tools"`
	Guardrails        Guardrails     `json:"guardrails"`
	MaxConcurrentRuns int            `json:"max_concurrent_runs"`
	// MaxConcurrentRunsPerPod repeats the total under its old name until a contract step drops the column.
	MaxConcurrentRunsPerPod int    `json:"max_concurrent_runs_per_pod"`
	Repository              string `json:"repository"`
	IdleTimeoutSecs         int    `json:"idle_timeout_secs"`
}

// environmentFields are the environment's settings an update compares.
type environmentFields struct {
	events.EnvironmentPayload
	Description string      `json:"description"`
	EgressHosts []string    `json:"egress_hosts"`
	Connectors  []Connector `json:"connectors"`
	Repository  string      `json:"repository"`
}

func newRunEntity(r Run) events.RunPayload {
	e := events.RunPayload{
		ID: r.ID, AgentID: r.AgentTypeID, Agent: r.AgentSlug, State: string(r.State), CreatedBy: r.CreatedBy,
		StartedAt: r.StartedAt, CompletedAt: r.CompletedAt, DeletedAt: r.DeletedAt,
	}
	if r.StartedBy != nil {
		e.TriggerID, e.DeliveryID = r.StartedBy.TriggerID, r.StartedBy.DeliveryID
		if s := r.StartedBy.Sender; s != nil {
			e.StartedByUserID, e.SenderExternalID, e.SenderMatch = s.UserID, s.ExternalID, s.Match
		}
	}
	if r.EnvironmentID != nil {
		e.EnvironmentID = *r.EnvironmentID
	}
	e.LinkChainID = r.LinkChainID
	return e
}

// createdEvent records the creation of run r with its sources after linking.
func createdEvent(r Run) events.Event {
	entity := newRunEntity(r)
	entity.Sources = sourcePayloads(r.Sources)
	return runEvent(events.RunCreated, r, entity)
}

// sourcePayloads are sources as an event carries them. An empty origin is direct.
func sourcePayloads(sources []RunSource) []events.RunSourcePayload {
	if len(sources) == 0 {
		return nil
	}
	out := make([]events.RunSourcePayload, len(sources))
	for i, s := range sources {
		p := events.RunSourcePayload{
			Kind: string(s.Kind), Provider: string(s.Provider), URL: s.URL, Label: s.Label,
			Origin: string(originOrDirect(s.Origin)), FromRun: s.FromRun,
		}
		if o := s.Object; o != nil {
			p.ObjectKey, p.ObjectKind, p.Ref = o.Key, string(o.Kind), o.Ref
		}
		out[i] = p
	}
	return out
}

func originOrDirect(o RunSourceOrigin) RunSourceOrigin {
	if o == "" {
		return RunSourceDirect
	}
	return o
}

// linkedEvent records a link of run r.
func linkedEvent(r Run, link runLink) events.Event {
	entity := newRunEntity(r)
	entity.Sources = sourcePayloads(r.Sources)
	entity.Link = &events.RunLinkPayload{ChainID: link.chainID, MergedChainIDs: link.merged}
	for _, s := range link.objects {
		entity.Link.Objects = append(entity.Link.Objects, events.RunLinkedObject{
			Key: s.Object.Key, Kind: string(s.Object.Kind), Origin: string(originOrDirect(s.Origin)),
		})
	}
	return runEvent(events.RunLinked, r, entity)
}

func newAgentEntity(at AgentType) events.AgentPayload {
	envs := make([]string, len(at.Environments))
	for i, e := range at.Environments {
		envs[i] = e.EnvironmentID
	}
	return events.AgentPayload{
		ID: at.ID, Slug: at.Slug, Name: at.Name, ModelID: at.ModelID, State: string(at.State),
		IdentityMode: string(at.IdentityMode.OrDefault()), EnvironmentIDs: envs, Connections: connectionNames(at.Connectors),
		Bundles: slices.Concat([]string{}, at.Bundles),
	}
}

func newAgentFields(at AgentType) agentFields {
	return agentFields{
		AgentPayload: newAgentEntity(at), Description: at.Description, SystemPrompt: at.SystemPrompt, Framework: at.Framework,
		GrantScopes: at.GrantScopes, Connectivity: at.Connectivity, Connectors: at.Connectors, MCPTools: at.MCPTools,
		Guardrails: at.Guardrails, MaxConcurrentRuns: at.MaxConcurrentRuns,
		MaxConcurrentRunsPerPod: at.MaxConcurrentRuns, Repository: at.Repository, IdleTimeoutSecs: at.IdleTimeoutSecs,
	}
}

func newEnvironmentEntity(env Environment) events.EnvironmentPayload {
	return events.EnvironmentPayload{
		ID: env.ID, Slug: env.Slug, Name: env.Name, SandboxImage: env.SandboxImage,
		Size:        events.EnvironmentSize{CPU: env.Size.CPU, Memory: env.Size.Memory, Disk: env.Size.Disk},
		Connections: connectionNames(env.Connectors),
	}
}

func newEnvironmentFields(env Environment) environmentFields {
	return environmentFields{
		EnvironmentPayload: newEnvironmentEntity(env), Description: env.Description, EgressHosts: env.EgressHosts,
		Connectors: env.Connectors, Repository: env.Repository,
	}
}

// connectionNames names the connections of an attachment list.
func connectionNames(connectors []Connector) []string {
	out := make([]string, len(connectors))
	for i, c := range connectors {
		out[i] = c.Connection
	}
	return out
}

// runEvent is an event about run r. The tenant, agent and loop guard attributes come from the row.
func runEvent(t events.Type, r Run, entity events.RunPayload, changed ...string) events.Event {
	e := runAttributes(t, r)
	e.Entity, e.Changed = entity, changed
	return e
}

// sandboxEvent is an event about the sandbox of run r.
func sandboxEvent(t events.Type, r Run, entity events.SandboxPayload) events.Event {
	e := runAttributes(t, r)
	e.Subject, e.Entity = e.Subject+"/sandbox", entity
	return e
}

// runAttributes is an event about run r with no payload yet.
func runAttributes(t events.Type, r Run) events.Event {
	return events.Event{
		Type: t, Tenant: r.TenantID, Subject: "runs/" + r.ID, RunID: r.ID, Agent: r.AgentSlug,
		CausedBy: r.CausedBy, ChainDepth: r.ChainDepth, Triggers: r.TriggerIDs,
	}
}

func agentEvent(t events.Type, at AgentType, changed []string) events.Event {
	return events.Event{Type: t, Tenant: at.TenantID, Subject: "agents/" + at.Slug, Agent: at.Slug, Entity: newAgentEntity(at), Changed: changed}
}

func environmentEvent(t events.Type, env Environment, changed []string) events.Event {
	return events.Event{Type: t, Tenant: env.TenantID, Subject: "environments/" + env.Slug, Entity: newEnvironmentEntity(env), Changed: changed}
}

// stateEventType is the event a state change records. idle to active is a new turn.
// AssignPod records pending to starting itself, with the pod.
func stateEventType(from, to RunState) (events.Type, bool) {
	switch to {
	case RunStateActive:
		switch from {
		case RunStateStarting:
			return events.RunStarted, true
		case RunStateIdle:
			return events.RunResumed, true
		}
		return "", false
	case RunStateIdle:
		return events.RunIdle, true
	case RunStateCompleted:
		return events.RunCompleted, true
	case RunStateFailed:
		return events.RunFailed, true
	case RunStateBudgetExhausted:
		return events.RunBudgetExhausted, true
	case RunStateTerminated:
		return events.RunTerminated, true
	}
	return "", false
}

// stateEvent is the event of run r entering its current state from from.
// A failed run carries lastError, its last run_error code, as error.
func stateEvent(from RunState, r Run, lastError string) (events.Event, bool) {
	t, ok := stateEventType(from, r.State)
	if !ok {
		return events.Event{}, false
	}
	changed := []string{"state"}
	if r.State.Terminal() && r.CompletedAt != nil {
		changed = append(changed, "completed_at")
	}
	entity := newRunEntity(r)
	if t == events.RunFailed {
		entity.Error = knownOr(lastError, events.Enum("run_error"), events.RunErrorUnknown)
	}
	return runEvent(t, r, entity, changed...), true
}

// recordsActivity lists the run_events types that may record a spine event. Per-call activity records none.
var recordsActivity = map[string]bool{
	"run_error": true, "turn_stopped": true, "guardrail_warning": true, "sandbox_status": true, eventSandboxEnvironment: true,
}

// runErrorsWithOwnEvent are run_error codes another event records. The session ends the run on
// subprocess_exit, empty_turn and budget_exhausted, and loop_detected precedes the guardrail pause.
var runErrorsWithOwnEvent = []string{events.RunErrorBudgetExhausted, events.RunErrorLoopDetected, events.RunErrorSubprocessExit, events.RunErrorEmptyTurn}

// activityEvent is the spine event that run_events row e of run r records, if any.
func activityEvent(r Run, e RunEvent) (events.Event, bool) {
	var p struct {
		Code, Reason, Phase, Action, Environment, Image string
	}
	if json.Unmarshal(e.Payload, &p) != nil {
		return events.Event{}, false
	}
	entity := newRunEntity(r)
	sandbox := events.SandboxPayload{RunID: r.ID, Environment: p.Environment, Image: p.Image}
	switch e.EventType {
	case "run_error":
		// A run_error after the run ended describes the end, which its state event records.
		if r.State.Terminal() || slices.Contains(runErrorsWithOwnEvent, p.Code) {
			return events.Event{}, false
		}
		entity.Error = knownOr(p.Code, events.Enum("run_error"), events.RunErrorUnknown)
		return runEvent(events.RunErrored, r, entity), true
	case "turn_stopped":
		if p.Reason == "guardrail" {
			return runEvent(events.RunGuardrailPaused, r, entity), true
		}
		return runEvent(events.RunInterrupted, r, entity), true
	case "guardrail_warning":
		var g events.GuardrailFinding
		if json.Unmarshal(e.Payload, &g) != nil {
			return events.Event{}, false
		}
		g.Kind = knownOr(g.Kind, events.Enum("guardrail_kind"), events.GuardrailUnknown)
		entity.Guardrail = &g
		return runEvent(events.RunGuardrailWarned, r, entity), true
	case "sandbox_status":
		switch p.Phase {
		case "egress_ready":
			sandbox.Egress = "passed"
			return sandboxEvent(events.SandboxReady, r, sandbox), true
		case "egress_skipped":
			sandbox.Egress = "skipped"
			return sandboxEvent(events.SandboxReady, r, sandbox), true
		case "failed":
			return sandboxEvent(events.SandboxFailed, r, sandbox), true
		}
	case eventSandboxEnvironment:
		if p.Action == "replace" {
			return sandboxEvent(events.SandboxReplaced, r, sandbox), true
		}
		return sandboxEvent(events.SandboxCreated, r, sandbox), true
	}
	return events.Event{}, false
}

// messageEvent records a message sent to run r. from is the sending trigger, or
// nil. The envelope's koraprincipaltype says who sent it.
func messageEvent(r Run, from *StartedByTrigger, sources []RunSource) events.Event {
	entity := newRunEntity(r)
	entity.MessageSources = sourcePayloads(sources)
	if from != nil {
		entity.SenderTriggerID = from.TriggerID
		if s := from.Sender; s != nil {
			entity.MessageSenderExternalID, entity.MessageSenderUserID = s.ExternalID, s.UserID
			entity.MessageSenderMatch, entity.MessageSenderProvider = s.Match, s.Provider
		}
	}
	return runEvent(events.RunMessageReceived, r, entity)
}

// sandboxDeletedEvent records the removal of run r's sandbox.
func sandboxDeletedEvent(r Run) events.Event {
	return sandboxEvent(events.SandboxDeleted, r, events.SandboxPayload{RunID: r.ID})
}

// knownOr is v when values holds it, and unknown otherwise, so an event's value stays in its schema enum.
func knownOr(v string, values []string, unknown string) string {
	if slices.Contains(values, v) {
		return v
	}
	return unknown
}

func newGraderEntity(g Grader) events.GraderPayload {
	return events.GraderPayload{
		ID: g.ID, Name: g.Name, AgentID: g.AgentTypeID, Agent: g.AgentSlug, Description: g.Description,
		MinPassRate: g.MinPassRate, Version: g.CurrentVersion, Repository: g.Repository,
	}
}

func graderEvent(t events.Type, g Grader, changed []string) events.Event {
	return events.Event{Type: t, Tenant: g.TenantID, Subject: "graders/" + g.Name, Agent: g.AgentSlug, Entity: newGraderEntity(g), Changed: changed}
}
