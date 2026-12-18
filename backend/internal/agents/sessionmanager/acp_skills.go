package sessionmanager

import (
	"errors"
	"os"
	"path/filepath"

	acp "github.com/coder/acp-go-sdk"

	"github.com/runkora/kora/backend/internal/agents/sandbox/runfs"
	"github.com/runkora/kora/backend/internal/platform/gitblob"
	"github.com/runkora/kora/backend/internal/platform/harnesses"
)

// acpSkills indexes delivered manifests by runner path and Git blob ID.
// A checkout can contain a different skill with the same name.
type acpSkills struct {
	workDir string
	root    string
	names   map[string]bool
	sizes   map[int64]bool
	bySHA   map[string]string // an empty name marks a shared blob
}

func indexACPSkills(workDir string, skills []SessionSkill) acpSkills {
	if len(skills) == 0 {
		return acpSkills{}
	}
	s := acpSkills{
		workDir: workDir, root: runfs.SkillsDir(workDir),
		names: make(map[string]bool, len(skills)),
		sizes: make(map[int64]bool, len(skills)),
		bySHA: make(map[string]string, len(skills)),
	}
	for _, skill := range skills {
		if skill.Check() != nil {
			continue
		}
		_, duplicate := s.names[skill.Name]
		s.names[skill.Name] = false
		if duplicate || skill.Commit == "" {
			continue
		}
		for _, f := range skill.Files {
			if f.Path != "SKILL.md" {
				continue
			}
			if s.names[skill.Name] {
				s.names[skill.Name] = false
				break
			}
			s.names[skill.Name] = true
			s.sizes[f.Size] = true
			if _, exists := s.bySHA[f.SHA]; exists {
				s.bySHA[f.SHA] = ""
			} else {
				s.bySHA[f.SHA] = skill.Name
			}
		}
	}
	return s
}

// Each adapter decides whether its tool can strip a final newline.
const (
	preservesFinalLF = false
	mayOmitFinalLF   = true
)

// Most tool output cannot match any delivered file size. Hash only candidates.
func (s acpSkills) matchManifest(text string, omittedLF bool) string {
	if text == "" {
		return ""
	}
	n := int64(len(text))
	var name string
	var found bool
	if s.sizes[n] {
		name, found = s.bySHA[gitblob.SHA([]byte(text))]
	}
	if omittedLF && s.sizes[n+1] {
		if other, ok := s.bySHA[gitblob.SHA([]byte(text+"\n"))]; ok {
			if found {
				return ""
			}
			name = other
		}
	}
	if !s.names[name] {
		return ""
	}
	return name
}

// A read can name a whole file and return just one line. Both the location
// and the returned contents must identify the same delivered revision.
func (c *acpToolCall) manifestRead(harness, path, text string, omittedLF bool) *SkillLoad {
	if c.ambiguous || c.kind != acp.ToolKindRead || c.location != path || filepath.Base(path) != "SKILL.md" {
		return nil
	}
	dir := filepath.Dir(path)
	name := filepath.Base(dir)
	if path != filepath.Join(dir, "SKILL.md") || !c.skills.owns(name, dir) || c.skills.matchManifest(text, omittedLF) != name {
		return nil
	}
	return &SkillLoad{Name: name, Harness: harness, Kind: harnesses.SkillLoadManifestRead}
}

// Shell output can prove that the instructions were returned even when
// the adapter reports only the working directory.
func (c *acpToolCall) shellManifest(harness, text string, omittedLF bool) *SkillLoad {
	if c.ambiguous || c.kind != acp.ToolKindExecute {
		return nil
	}
	in, _ := c.input.(map[string]any)
	if c.location != "" && in["cwd"] != c.location {
		return nil
	}
	name := c.skills.matchManifest(text, omittedLF)
	if name == "" {
		return nil
	}
	return &SkillLoad{Name: name, Harness: harness, Kind: harnesses.SkillLoadManifestContent}
}

// Claude's native Skill call supplies a name without its source directory.
// A checkout or user skill with that name makes attribution ambiguous.
// Check at call time because the checkout can arrive after the session starts.
func (s acpSkills) uniqueClaudeSkill(name string) bool {
	if !s.names[name] {
		return false
	}
	root, err := os.OpenRoot(s.workDir)
	if err != nil {
		return false
	}
	defer root.Close()
	for _, base := range []string{".", filepath.Base(runfs.HomeDir(s.workDir))} {
		for _, candidate := range []string{filepath.Join(base, skillsClaudeDir, name), filepath.Join(base, ".claude/commands", name+".md")} {
			if _, err := root.Lstat(candidate); !errors.Is(err, os.ErrNotExist) {
				return false
			}
		}
	}
	return true
}

// owns compares exact adapter paths. Cleaning a supplied path could admit a
// different directory through a symlink and "..".
func (s acpSkills) owns(name, dir string) bool {
	return s.names[name] && (dir == filepath.Join(s.root, skillsClaudeDir, name) || dir == filepath.Join(s.root, skillsAgentsDir, name))
}
