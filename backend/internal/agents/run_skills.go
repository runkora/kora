package agents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/runkora/kora/backend/internal/platform/clients/sessionmanager"
	skillsclient "github.com/runkora/kora/backend/internal/platform/clients/skills"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// Run skills (docs/adr/2026-11-26-skill-bundles.md, Decisions 5, 6 and 8).

// runSkillResolver resolves an agent's bundles to the skills a run starts with.
// The skills-service client implements it.
type runSkillResolver interface {
	ResolveRunSkills(ctx context.Context, tenantID string, bundles []string) (skillsclient.RunSkills, error)
}

// SetSkillResolver starts each run with the skills of its agent's bundles.
func (s *RunService) SetSkillResolver(r runSkillResolver) { s.skills = r }

// runSkills is what a run starts with: the manifests to deliver, the record
// kept on the run without manifests, and the digest key of each delivered skill.
type runSkills struct {
	deliver []sessionmanager.SessionSkill
	record  json.RawMessage
	keys    []string
}

// Why kora-agents records a run's skills as not delivered: skills-service did
// not answer, or a skill holds a name an earlier skill holds.
const (
	skillsUnavailable  = "skills_unavailable"
	skillDuplicateName = "duplicate_name"
)

// resolveRunSkills resolves at's bundles. A failed call starts the run with no
// skills and records skills_unavailable. A skill session-manager would not
// write, for its name or a file path, or for a name an earlier skill holds, is
// recorded as not delivered with why.
func (s *RunService) resolveRunSkills(ctx context.Context, at AgentType, runID string) runSkills {
	out := runSkills{keys: []string{}}
	if s.skills == nil || len(at.Bundles) == 0 {
		return out
	}
	resolved, err := s.skills.ResolveRunSkills(ctx, at.TenantID, at.Bundles)
	if err != nil {
		s.logger.Warn(ctx, "skill resolution failed, the run starts without skills",
			logging.Field{Key: "run_id", Value: runID}, logging.Field{Key: "error", Value: err.Error()})
		resolved = skillsclient.RunSkills{Bundles: []skillsclient.RunBundle{}, Skills: []skillsclient.RunSkill{}, Error: skillsUnavailable}
		for _, slug := range at.Bundles {
			resolved.Bundles = append(resolved.Bundles, skillsclient.RunBundle{Slug: slug, Skills: []skillsclient.SkillRef{}})
		}
		out.keys = []string{skillsUnavailable}
	}
	names := map[string]bool{}
	for i, skill := range resolved.Skills {
		if skill.Error == "" {
			deliver := sessionmanager.SessionSkill{Name: skill.Name, Marketplace: skill.Marketplace, Path: skill.Path, Commit: skill.Commit,
				Bundles: skill.Bundles, Files: sessionFiles(skill.Files)}
			if skill.Error = skillRejection(deliver, names); skill.Error == "" {
				names[skill.Name] = true
				skill.Digest = manifestDigest(deliver.Files)
				out.deliver = append(out.deliver, deliver)
				out.keys = append(out.keys, skill.Marketplace+":"+skill.Path+"@"+skill.Commit)
			} else {
				s.logger.Warn(ctx, "bundle skill left out of the run", logging.Field{Key: "run_id", Value: runID},
					logging.Field{Key: "marketplace", Value: skill.Marketplace}, logging.Field{Key: "path", Value: skill.Path},
					logging.Field{Key: "reason", Value: skill.Error})
			}
		}
		skill.Files = nil
		resolved.Skills[i] = skill
	}
	slices.Sort(out.keys)
	// Marshal cannot fail: the record holds only strings, numbers and slices of them.
	out.record, _ = json.Marshal(resolved)
	return out
}

// sessionFiles is a manifest in session-manager's wire form.
func sessionFiles(files []skillsclient.SkillFile) []sessionmanager.SkillFile {
	out := make([]sessionmanager.SkillFile, len(files))
	for i, f := range files {
		out[i] = sessionmanager.SkillFile{Path: f.Path, Size: f.Size, SHA: f.SHA, Executable: f.Executable}
	}
	return out
}

// manifestDigest names a manifest by the SHA-256 of its files in path order.
func manifestDigest(files []sessionmanager.SkillFile) string {
	lines := make([]string, len(files))
	for i, f := range files {
		lines[i] = fmt.Sprintf("%s\x00%s\x00%t", f.Path, f.SHA, f.Executable)
	}
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}

// skillRejection is the reason code session-manager would not write s for, or "".
func skillRejection(s sessionmanager.SessionSkill, names map[string]bool) string {
	switch err := s.Check(); {
	case errors.Is(err, sessionmanager.ErrSkillName):
		return sessionmanager.ErrSkillName.Error()
	case errors.Is(err, sessionmanager.ErrSkillPath):
		return sessionmanager.ErrSkillPath.Error()
	case names[s.Name]:
		return skillDuplicateName
	}
	return ""
}
