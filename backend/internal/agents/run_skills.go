package agents

import (
	"context"
	"encoding/json"
	"slices"
	"time"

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

// resolveTimeout bounds resolution within a start attempt, so the session still has time to be created.
const resolveTimeout = 10 * time.Second

// resolveRunSkills resolves at's bundles. A failed call starts the run with no
// skills. A skill session-manager would not write, for its name or a file path,
// or for a name an earlier skill holds, is left out like an unserved one.
func (s *RunService) resolveRunSkills(ctx context.Context, at AgentType, runID string) runSkills {
	out := runSkills{keys: []string{}}
	if s.skills == nil || len(at.Bundles) == 0 {
		return out
	}
	resolveCtx, cancel := context.WithTimeout(ctx, resolveTimeout)
	defer cancel()
	resolved, err := s.skills.ResolveRunSkills(resolveCtx, at.TenantID, at.Bundles)
	if err != nil {
		s.logger.Warn(ctx, "skill resolution failed, the run starts without skills",
			logging.Field{Key: "run_id", Value: runID}, logging.Field{Key: "error", Value: err.Error()})
		return out
	}
	kept := resolved.Skills[:0]
	names := map[string]bool{}
	for _, skill := range resolved.Skills {
		if skill.Error == "" {
			deliver := sessionmanager.SessionSkill{Name: skill.Name, Files: skill.Files, Executable: skill.Executable}
			if !deliver.Writable() || names[skill.Name] {
				s.logger.Warn(ctx, "bundle skill left out of the run", logging.Field{Key: "run_id", Value: runID},
					logging.Field{Key: "marketplace", Value: skill.Marketplace}, logging.Field{Key: "path", Value: skill.Path})
				continue
			}
			names[skill.Name] = true
			out.deliver = append(out.deliver, deliver)
			out.keys = append(out.keys, skill.Marketplace+":"+skill.Path+"@"+skill.Commit)
		}
		skill.Files, skill.Executable = nil, nil
		kept = append(kept, skill)
	}
	resolved.Skills = kept
	for i, b := range resolved.Bundles {
		resolved.Bundles[i].Skills = slices.DeleteFunc(b.Skills, func(ref skillsclient.SkillRef) bool {
			return !slices.ContainsFunc(kept, func(s skillsclient.RunSkill) bool { return s.Marketplace == ref.Marketplace && s.Path == ref.Path })
		})
	}
	slices.Sort(out.keys)
	// Marshal cannot fail: the record holds only strings and slices of them.
	out.record, _ = json.Marshal(resolved)
	return out
}
