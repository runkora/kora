package agents

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/runkora/kora/backend/internal/platform/clients/sessionmanager"
	skillsclient "github.com/runkora/kora/backend/internal/platform/clients/skills"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// Run skills (docs/adr/2026-11-26-skill-bundles.md, Decisions 5 and 8).

// runSkillResolver resolves an agent's bundles to the skills a run starts with.
// The skills-service client implements it.
type runSkillResolver interface {
	ResolveRunSkills(ctx context.Context, tenantID string, bundles []string) (skillsclient.RunSkills, error)
}

// SetSkillResolver starts each run with the skills of its agent's bundles.
func (s *RunService) SetSkillResolver(r runSkillResolver) { s.skills = r }

// runSkills is what a run starts with: the skills to deliver, the record kept
// on the run without file content, and the digest key of each delivered skill.
type runSkills struct {
	deliver []sessionmanager.SessionSkill
	record  json.RawMessage
	keys    []string
}

// resolveRunSkills resolves at's bundles. A failed call starts the run with no skills.
func (s *RunService) resolveRunSkills(ctx context.Context, at AgentType, runID string) runSkills {
	out := runSkills{keys: []string{}}
	if s.skills == nil || len(at.Bundles) == 0 {
		return out
	}
	resolved, err := s.skills.ResolveRunSkills(ctx, at.TenantID, at.Bundles)
	if err != nil {
		s.logger.Warn(ctx, "skill resolution failed, the run starts without skills",
			logging.Field{Key: "run_id", Value: runID}, logging.Field{Key: "error", Value: err.Error()})
		return out
	}
	for i, skill := range resolved.Skills {
		if skill.Error == "" {
			out.deliver = append(out.deliver, sessionmanager.SessionSkill{Name: skill.Name, Files: skill.Files})
			out.keys = append(out.keys, skill.Marketplace+":"+skill.Path+"@"+skill.Commit)
		}
		resolved.Skills[i].Files = nil
	}
	slices.Sort(out.keys)
	// Marshal cannot fail: the record holds only strings and slices of them.
	out.record, _ = json.Marshal(resolved)
	return out
}
