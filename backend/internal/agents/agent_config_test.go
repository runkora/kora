package agents

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/runkora/kora/backend/internal/platform/clients/sessionmanager"
)

func digestAgent() AgentType {
	model := "kora/sonnet"
	return AgentType{
		ID: "at-1", TenantID: "t1", Slug: "bot",
		SystemPrompt: "You review pull requests.",
		Framework:    AgentFrameworkClaudeCode,
		ModelID:      &model,
		GrantScopes:  []string{"inference:invoke", "events:read"},
		MCPTools:     []string{"mcp:github:get_pr:use", "mcp:argocd:sync:use"},
		Connectors:   []Connector{{Connection: "github", Actions: []string{"issues:write", "contents:read"}}},
		Environments: []AgentEnvironment{{EnvironmentID: "env-b"}, {EnvironmentID: "env-a", IsDefault: true}},
	}
}

func digestAccess() *EffectiveAccess {
	return &EffectiveAccess{
		Hosts:           []string{"b.example.com", "a.example.com"},
		Connectors:      []Connector{{Connection: "github", Actions: []string{"contents:read"}}},
		ConnectorEgress: []ConnectorEgress{{Connection: "github", Hosts: []string{"github.com", "api.github.com"}}},
	}
}

// digestGuardrails resolves at's guardrails as the session request does, with fixed sandbox settings.
func digestGuardrails(at AgentType) sessionmanager.RunGuardrails {
	return runGuardrails(SandboxGuardrails{ProvisionAttempts: 3}, at.Guardrails)
}

func TestAgentConfigDigest_StableAndOrderFree(t *testing.T) {
	want := agentConfigDigest(digestAgent(), digestAccess(), digestGuardrails(digestAgent()), true, "Kora", nil)
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(want) {
		t.Fatalf("digest %q is not sha256 hex", want)
	}
	if got := agentConfigDigest(digestAgent(), digestAccess(), digestGuardrails(digestAgent()), true, "Kora", nil); got != want {
		t.Errorf("the same config hashed to %s and %s", want, got)
	}

	// Lists whose order has no meaning do not move the digest.
	at, access := digestAgent(), digestAccess()
	at.MCPTools = []string{"mcp:argocd:sync:use", "mcp:github:get_pr:use"}
	at.GrantScopes = []string{"events:read", "inference:invoke"}
	at.Connectors[0].Actions = []string{"contents:read", "issues:write"}
	at.Environments = []AgentEnvironment{{EnvironmentID: "env-a", IsDefault: true}, {EnvironmentID: "env-b"}}
	access.Hosts = []string{"a.example.com", "b.example.com"}
	access.ConnectorEgress[0].Hosts = []string{"api.github.com", "github.com"}
	if got := agentConfigDigest(at, access, digestGuardrails(at), true, "Kora", nil); got != want {
		t.Errorf("reordered lists changed the digest")
	}
}

func TestAgentConfigDigest_ChangesWithEachInput(t *testing.T) {
	base := agentConfigDigest(digestAgent(), digestAccess(), digestGuardrails(digestAgent()), true, "Kora", nil)
	other := "kora/opus"
	for _, tc := range []struct {
		name   string
		change func(at *AgentType, access **EffectiveAccess, mount *bool, product *string)
	}{
		{"system prompt", func(at *AgentType, _ **EffectiveAccess, _ *bool, _ *string) { at.SystemPrompt += " Be brief." }},
		{"model", func(at *AgentType, _ **EffectiveAccess, _ *bool, _ *string) { at.ModelID = &other }},
		{"no model", func(at *AgentType, _ **EffectiveAccess, _ *bool, _ *string) { at.ModelID = nil }},
		{"framework", func(at *AgentType, _ **EffectiveAccess, _ *bool, _ *string) { at.Framework = "other" }},
		{"mcp tools", func(at *AgentType, _ **EffectiveAccess, _ *bool, _ *string) {
			at.MCPTools = append(at.MCPTools, "mcp:github:merge:use")
		}},
		{"connectors", func(at *AgentType, _ **EffectiveAccess, _ *bool, _ *string) {
			at.Connectors[0].Resources = []string{"kora"}
		}},
		{"grant scopes", func(at *AgentType, _ **EffectiveAccess, _ *bool, _ *string) {
			at.GrantScopes = append(at.GrantScopes, "runs:read")
		}},
		{"connectivity", func(at *AgentType, _ **EffectiveAccess, _ *bool, _ *string) {
			at.Connectivity = Connectivity{Mode: ConnectivityWhitelist, Hosts: []string{"c.example.com"}}
		}},
		{"environments", func(at *AgentType, _ **EffectiveAccess, _ *bool, _ *string) {
			at.Environments = at.Environments[:1]
		}},
		{"default environment", func(at *AgentType, _ **EffectiveAccess, _ *bool, _ *string) {
			at.Environments[0].IsDefault, at.Environments[1].IsDefault = true, false
		}},
		{"guardrails", func(at *AgentType, _ **EffectiveAccess, _ *bool, _ *string) {
			warn := DefaultRepeatedCallWarn + 1
			at.Guardrails.RepeatedCallWarn = &warn
		}},
		{"no brief", func(_ *AgentType, access **EffectiveAccess, _ *bool, _ *string) { *access = nil }},
		{"brief hosts", func(_ *AgentType, access **EffectiveAccess, _ *bool, _ *string) {
			(*access).Hosts = []string{"a.example.com"}
		}},
		{"brief open egress", func(_ *AgentType, access **EffectiveAccess, _ *bool, _ *string) { (*access).Open = true }},
		{"brief connectors", func(_ *AgentType, access **EffectiveAccess, _ *bool, _ *string) {
			(*access).Connectors[0].Actions = []string{"issues:write"}
		}},
		{"brief connector hosts", func(_ *AgentType, access **EffectiveAccess, _ *bool, _ *string) {
			(*access).ConnectorEgress[0].Hosts = []string{"github.com"}
		}},
		{"sandbox mount", func(_ *AgentType, _ **EffectiveAccess, mount *bool, _ *string) { *mount = false }},
		{"product", func(_ *AgentType, _ **EffectiveAccess, _ *bool, product *string) { *product = "Other" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at, access, mount, product := digestAgent(), digestAccess(), true, "Kora"
			tc.change(&at, &access, &mount, &product)
			if agentConfigDigest(at, access, digestGuardrails(at), mount, product, nil) == base {
				t.Errorf("changing the %s kept the digest", tc.name)
			}
		})
	}
}

// The delivered skills move the digest, a new commit included, and their order does not.
func TestAgentConfigDigest_Skills(t *testing.T) {
	digest := func(skills ...string) string {
		return agentConfigDigest(digestAgent(), digestAccess(), digestGuardrails(digestAgent()), true, "Kora", skills)
	}
	base := digest("m:skills/a@c1", "m:skills/b@c1")
	if digest("m:skills/b@c1", "m:skills/a@c1") != base {
		t.Error("reordered skills changed the digest")
	}
	if digest("m:skills/a@c2", "m:skills/b@c1") == base || digest("m:skills/a@c1") == base || digest() == base {
		t.Error("a changed commit or skill set kept the digest")
	}
}

// Fields that are not config, like the agent's name or state, do not move the digest.
func TestAgentConfigDigest_IgnoresNonConfigFields(t *testing.T) {
	base := agentConfigDigest(digestAgent(), digestAccess(), digestGuardrails(digestAgent()), true, "Kora", nil)
	at := digestAgent()
	at.Name, at.Description, at.State, at.MaxConcurrentRuns = "Renamed", "New text", AgentTypeStateProvisioning, 9
	if agentConfigDigest(at, digestAccess(), digestGuardrails(at), true, "Kora", nil) != base {
		t.Error("a non-config field changed the digest")
	}
}

// Two runs of one agent store the same digest though their briefs name different workspaces.
func TestStartClaimed_RecordsAgentConfig(t *testing.T) {
	f, repo, _, sm := schedulerService(t)
	f.run.cfg.SandboxMount = true
	f.run.SetScopeResolver(NewScopeResolver(nil, nil))

	var digests, prompts []string
	for range 2 {
		run, err := f.run.StartRun(startCtx(), StartRunRequest{AgentTypeID: "at-1", InitialMessage: "fix the build"})
		if err != nil {
			t.Fatalf("StartRun: %v", err)
		}
		claimed, claimedAt := claimRun(repo, run.ID)
		f.run.startClaimed(context.Background(), claimed, claimedAt)
		stored := repo.runs[run.ID]
		if stored.AgentConfig == nil {
			t.Fatal("the started run has no agent_config")
		}
		digests = append(digests, *stored.AgentConfig)
		prompts = append(prompts, sm.sessions[len(sm.sessions)-1].SystemPrompt)
	}
	if prompts[0] == prompts[1] {
		t.Fatal("the two runs' briefs are identical, so the workspace dir is not exercised")
	}
	if digests[0] != digests[1] {
		t.Errorf("two runs of one agent stored digests %s and %s", digests[0], digests[1])
	}
}

// A failed digest write leaves the run queued and creates no session.
func TestStartClaimed_AgentConfigWriteFailureReleases(t *testing.T) {
	f, repo, _, sm := schedulerService(t)
	repo.initRunAgentConfigErr = errors.New("connection reset")
	run, err := f.run.StartRun(startCtx(), StartRunRequest{AgentTypeID: "at-1"})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	claimed, claimedAt := claimRun(repo, run.ID)
	f.run.startClaimed(context.Background(), claimed, claimedAt)
	if repo.runs[run.ID].State != RunStatePending || repo.released != 1 || len(sm.sessions) != 0 {
		t.Errorf("state=%s released=%d sessions=%d, want pending, 1, 0", repo.runs[run.ID].State, repo.released, len(sm.sessions))
	}
	if repo.keptCharge != 0 {
		t.Errorf("a transient failure kept the claim charge %d times, want it refunded", repo.keptCharge)
	}
}

// A failed write after the session exists keeps the start and the digest stored before the session.
func TestStartClaimed_AgentConfigReplaceFailureKeepsStart(t *testing.T) {
	f, repo, _, sm := schedulerService(t)
	repo.setRunAgentConfigErr = errors.New("connection reset")
	run, err := f.run.StartRun(startCtx(), StartRunRequest{AgentTypeID: "at-1"})
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	claimed, claimedAt := claimRun(repo, run.ID)
	f.run.startClaimed(context.Background(), claimed, claimedAt)
	if got := repo.runs[run.ID]; got.State != RunStateActive || got.AgentConfig == nil || len(sm.sessions) != 1 {
		t.Errorf("state=%s agent_config=%v sessions=%d, want active, a digest, 1", got.State, got.AgentConfig, len(sm.sessions))
	}
}

// A retry that creates its session stores its own digest. A retry that conflicts keeps the digest of the earlier session.
func TestStartClaimed_RetryAgentConfig(t *testing.T) {
	lost := &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}
	for _, tc := range []struct {
		name     string
		closeErr error
		second   error
		wantNew  bool
	}{
		{"new session", nil, nil, true},
		{"close failed then new session", errors.New("pod unreachable"), nil, true},
		{"close failed then conflict", errors.New("pod unreachable"), fmt.Errorf("%w: status 409", sessionmanager.ErrSessionConflict), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, repo, _, sm := schedulerService(t)
			repo.agentTypes["at-1"].Bundles = []string{"review"}
			resolver := &fakeSkillResolver{res: resolvedSkills()}
			f.run.SetSkillResolver(resolver)
			sm.closeSessionErr = tc.closeErr
			f.run.sm = &scriptedSM{mockSMClient: sm, errs: []error{lost, tc.second}}
			run, err := f.run.StartRun(startCtx(), StartRunRequest{AgentTypeID: "at-1"})
			if err != nil {
				t.Fatalf("StartRun: %v", err)
			}
			claimed, claimedAt := claimRun(repo, run.ID)
			f.run.startClaimed(context.Background(), claimed, claimedAt)
			first := repo.runs[run.ID].AgentConfig

			resolver.res = resolvedSkills()
			resolver.res.Skills[0].Commit = "c2"
			repo.mu.Lock()
			repo.agentTypes["at-1"].SystemPrompt += " Edited."
			repo.mu.Unlock()
			claimed, claimedAt = claimRun(repo, run.ID)
			f.run.startClaimed(context.Background(), claimed, claimedAt)
			got := repo.runs[run.ID].AgentConfig

			if repo.runs[run.ID].State != RunStateActive || got == nil {
				t.Fatalf("state=%s agent_config=%v, want active with a digest", repo.runs[run.ID].State, got)
			}
			if skills := repo.runs[run.ID].Skills; tc.wantNew {
				if !strings.Contains(string(skills), `"commit":"c2"`) {
					t.Errorf("skills = %s, want second commit", skills)
				}
			} else if len(skills) != 0 {
				t.Errorf("unconfirmed delivery recorded skills = %s", skills)
			}
			if changed := first == nil || *got != *first; changed != tc.wantNew {
				t.Errorf("digest changed = %v, want %v", changed, tc.wantNew)
			}
		})
	}
}

// The first attempt fails before creation. The second lands but its response
// is lost, so the third recovers the second attempt's record from the pod.
func TestStartClaimed_ConflictRecoversWinningAttempt(t *testing.T) {
	f, repo, _, sm := schedulerService(t)
	repo.agentTypes["at-1"].Bundles = []string{"review"}
	resolver := &fakeSkillResolver{}
	f.run.SetSkillResolver(resolver)
	sm.closeSessionErr = errors.New("pod unreachable")
	lost := &net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}
	scripted := &scriptedSM{mockSMClient: sm, errs: []error{lost, lost}}
	f.run.sm = scripted
	run, err := f.run.StartRun(startCtx(), StartRunRequest{AgentTypeID: "at-1"})
	if err != nil {
		t.Fatal(err)
	}
	var winner sessionmanager.StartRecord
	for _, commit := range []string{"c1", "c2", "c3"} {
		resolver.res = resolvedSkills()
		resolver.res.Skills[0].Commit = commit
		claimed, at := claimRun(repo, run.ID)
		f.run.startClaimed(t.Context(), claimed, at)
		if commit == "c2" {
			if scripted.record == nil {
				t.Fatal("missing session start record")
			}
			winner = *scripted.record
			scripted.errs = append(scripted.errs, &sessionmanager.SessionConflict{Record: winner})
		}
	}

	got := repo.runs[run.ID]
	if got.State != RunStateActive || got.AgentConfig == nil || *got.AgentConfig != winner.Digest || !strings.Contains(string(got.Skills), `"commit":"c2"`) {
		t.Fatalf("state=%s digest=%v skills=%s, want second attempt", got.State, got.AgentConfig, got.Skills)
	}
}
