package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"unicode"

	sandboxfolder "github.com/runkora/kora/backend/internal/agents/sandbox/folder"
	"sigs.k8s.io/yaml"
)

// repoSkillPatterns match the skills of each repository in the sandbox folder
// (docs/adr/2026-11-26-skill-bundles.md, Decision 7).
var repoSkillPatterns = []string{"*/.claude/skills/*/SKILL.md", "*/.agents/skills/*/SKILL.md"}

const (
	// maxSkillsPerCommand bounds the SKILL.md files one command reads. The rest are read after the next command.
	maxSkillsPerCommand = 50
	// maxSkillFileBytes bounds the read of one SKILL.md. The frontmatter is at the top.
	maxSkillFileBytes = 64 << 10
	// maxOutputForAnnouncement is the output size past which the announcement waits for the next command.
	// Claude Code moves larger output to a file and shows only its start.
	maxOutputForAnnouncement = 16 << 10
	// maxAnnouncementBytes bounds one announcement, so a held one stays well inside the next command's start.
	maxAnnouncementBytes = 8 << 10
	// trailerReserve is the room kept for the "and N more skills" line.
	trailerReserve = 64
)

// skillAnnouncer tells the agent about repository skills, each SKILL.md path once per process.
type skillAnnouncer struct {
	dir       string
	mu        sync.Mutex
	announced map[string]bool
	// held is an announcement that waits for the start of the next command's output.
	held string
}

// sendHeld sends the held announcement, if any, before a command's output.
// It keeps the announcement held when the send fails.
func (a *skillAnnouncer) sendHeld(send func(string) error) error {
	if a == nil {
		return nil
	}
	// The send runs outside the lock, so a stalled stream does not block other commands.
	a.mu.Lock()
	held := a.held
	a.held = ""
	a.mu.Unlock()
	if held == "" {
		return nil
	}
	if err := send(strings.TrimPrefix(held, "\n") + "\n"); err != nil {
		a.mu.Lock()
		a.held = held + a.held
		a.mu.Unlock()
		return err
	}
	return nil
}

// newSkillAnnouncer returns nil without a workspace, which announces nothing.
func newSkillAnnouncer(workspace string) *skillAnnouncer {
	if workspace == "" {
		return nil
	}
	return &skillAnnouncer{dir: filepath.Join(workspace, sandboxfolder.Dir), announced: map[string]bool{}}
}

// announce returns the skills not announced yet, as text to append to a command's output of
// the given size. After a larger output it holds them for the next command and returns "".
func (a *skillAnnouncer) announce(output int) string {
	if a == nil {
		return ""
	}
	paths := a.skillPaths()

	a.mu.Lock()
	defer a.mu.Unlock()
	hold := output > maxOutputForAnnouncement
	// Held text shares the budget, so held text stays within maxAnnouncementBytes.
	budget := maxAnnouncementBytes - trailerReserve
	if hold {
		budget -= len(a.held)
	}
	// Only a skill line longer than the whole budget is written past it, so nothing waits forever.
	forceFirst := !hold || a.held == ""
	var b strings.Builder
	repo, read, more := "", 0, 0
	for i, path := range paths {
		if a.announced[path] {
			continue
		}
		if read == maxSkillsPerCommand {
			break
		}
		read++
		entry, ok := skillLine(path)
		if !ok {
			a.announced[path] = true
			continue
		}
		rel, _ := filepath.Rel(a.dir, path)
		r, _, _ := strings.Cut(rel, string(filepath.Separator))
		if r != repo {
			entry = fmt.Sprintf("\nSkills found in %s:\n", r) + entry
		}
		// Past the budget this skill and the rest wait for a later command.
		if b.Len()+len(entry) > budget && (b.Len() > 0 || !forceFirst) {
			more = a.unannounced(paths[i:])
			break
		}
		repo = r
		a.announced[path] = true
		b.WriteString(entry)
	}
	if more > 0 && b.Len() > 0 {
		fmt.Fprintf(&b, "- and %d more skills, listed after the next command\n", more)
	}
	if hold {
		a.held += b.String()
		return ""
	}
	return b.String()
}

// skillPaths lists the SKILL.md paths of the sandbox's repositories, sorted so each
// repository's skills stay together in a stable order.
func (a *skillAnnouncer) skillPaths() []string {
	var paths []string
	for _, pattern := range repoSkillPatterns {
		// Glob fails only on a malformed pattern.
		matches, _ := filepath.Glob(filepath.Join(a.dir, pattern))
		paths = append(paths, matches...)
	}
	sort.Strings(paths)
	return paths
}

// skillLine is a skill's announcement line. It reports false for a skill that is never announced.
func skillLine(path string) (string, bool) {
	// A control character in the path, such as a newline in a folder name, could forge announcement lines.
	if strings.ContainsFunc(path, unicode.IsControl) {
		return "", false
	}
	name, description, ok := readSkillFrontmatter(path)
	if !ok {
		return "", false
	}
	return fmt.Sprintf("- %s: %s (file: %s)\n", name, description, path), true
}

// unannounced counts the paths not announced yet. The caller holds a.mu.
func (a *skillAnnouncer) unannounced(paths []string) int {
	n := 0
	for _, p := range paths {
		if !a.announced[p] {
			n++
		}
	}
	return n
}

// readSkillFrontmatter reads name and description from a SKILL.md's YAML frontmatter.
// It reports false for a file without both.
func readSkillFrontmatter(path string) (name, description string, ok bool) {
	// O_NONBLOCK keeps a FIFO from blocking the open, and only a regular file is read.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", "", false
	}
	defer func() { _ = f.Close() }()
	if fi, statErr := f.Stat(); statErr != nil || !fi.Mode().IsRegular() {
		return "", "", false
	}
	head, err := io.ReadAll(io.LimitReader(f, maxSkillFileBytes))
	if err != nil {
		return "", "", false
	}
	block, ok := frontmatterBlock(string(head))
	if !ok {
		return "", "", false
	}
	var fm struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	// Hand-written frontmatter is often not strict YAML, as in "description: Use when: ...".
	// Then the single-line values are used.
	if err := yaml.Unmarshal([]byte(block), &fm); err != nil {
		fm.Name, fm.Description = lineValue(block, "name"), lineValue(block, "description")
	}
	name, description = oneLine(fm.Name), oneLine(fm.Description)
	return name, description, name != "" && description != ""
}

// frontmatterBlock returns the text between an opening "---" line and the next "---" line.
func frontmatterBlock(s string) (string, bool) {
	lines := strings.Split(strings.TrimPrefix(s, "\ufeff"), "\n")
	if strings.TrimSpace(lines[0]) != "---" {
		return "", false
	}
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			return strings.Join(lines[1:i], "\n"), true
		}
	}
	return "", false
}

// lineValue returns the value of an unindented "key: value" line, without surrounding quotes.
// A block scalar's text is on the following lines, so it returns "" for one.
func lineValue(block, key string) string {
	for line := range strings.SplitSeq(block, "\n") {
		if v, ok := strings.CutPrefix(line, key+":"); ok {
			v = strings.TrimSpace(v)
			if strings.HasPrefix(v, "|") || strings.HasPrefix(v, ">") {
				return ""
			}
			if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
				v = v[1 : len(v)-1]
			}
			return v
		}
	}
	return ""
}

// maxSkillFieldRunes bounds an announced name or description, the Agent Skills limit for a description.
const maxSkillFieldRunes = 1024

// oneLine collapses whitespace and control characters to single spaces and bounds the length.
func oneLine(s string) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if r := []rune(s); len(r) > maxSkillFieldRunes {
		s = string(r[:maxSkillFieldRunes]) + "..."
	}
	return s
}
