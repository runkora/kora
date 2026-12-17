package sessionmanager

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The keys Codex needs to run headless sit above the first table, and the
// runtime server's keys sit in its own table ahead of its env subtable.
func TestWriteCodexHome_HeadlessKeys(t *testing.T) {
	p := testCodexProfile()
	workDir := t.TempDir()
	if _, err := p.Prepare(workDir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(workDir, ".codex", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	first := strings.Index(got, "\n[")
	for _, key := range []string{`sandbox_mode = "danger-full-access"`, `approval_policy = "never"`} {
		if i := strings.Index(got, key); i < 0 || i > first {
			t.Errorf("%q missing or not top-level:\n%s", key, got)
		}
	}
	features := got[strings.Index(got, "[features]"):]
	if end := strings.Index(features[1:], "\n["); end >= 0 {
		features = features[:end+1]
	}
	for _, key := range []string{"shell_tool = true", "shell_snapshot = false", "skill_mcp_dependency_install = false", "hooks = false"} {
		if !strings.Contains(features, key) {
			t.Errorf("[features] lacks %q", key)
		}
	}
	runtime := got[strings.Index(got, "[mcp_servers.runtime]\n"):strings.Index(got, "[mcp_servers.runtime.env]")]
	for _, key := range []string{`default_tools_approval_mode = "approve"`, `env_vars = ["KORA_RUN_TOKEN"]`} {
		if !strings.Contains(runtime, key) {
			t.Errorf("runtime table lacks %q:\n%s", key, runtime)
		}
	}
	if env := got[strings.Index(got, "[mcp_servers.runtime.env]"):]; !strings.Contains(env, `KORA_RUN_ID              = "run-1"`) {
		t.Errorf("runtime env lacks the run id:\n%s", env)
	}
}

// The root keeps the agent's system prompt in developer_instructions. Every role
// a spawn can name points at the image's role file, whose developer_instructions
// are the sandbox instructions alone: Codex would otherwise copy the root's into
// each subagent.
func TestWriteCodexHome_SubagentRolesDropTheSystemPrompt(t *testing.T) {
	p := testCodexProfile()
	p.cfg.SystemPrompt = "SYS"
	workDir := t.TempDir()
	if _, err := p.Prepare(workDir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(workDir, ".codex", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	if !strings.Contains(got, `developer_instructions = "SYS\n\n`+sandboxToolInstructions+`"`) {
		t.Errorf("root developer_instructions lack the system prompt:\n%s", got)
	}
	for _, role := range []string{"default", "explorer", "worker"} {
		i := strings.Index(got, "\n[agents."+role+"]\n")
		if i < 0 {
			t.Errorf("[agents.%s] missing", role)
			continue
		}
		table := got[i+1:]
		if end := strings.Index(table[1:], "\n["); end >= 0 {
			table = table[:end+1]
		}
		if !strings.Contains(table, `config_file = "/etc/codex/subagent-role.toml"`) || !strings.Contains(table, "\ndescription = ") {
			t.Errorf("[agents.%s] = %s", role, table)
		}
	}
}

// Codex reads a role's config_file at every spawn. The agent and its sandbox can
// write the run's workspace, so no config_file may sit under it, or a command
// could rewrite the config every later subagent loads.
func TestWriteCodexHome_RoleFilesOutsideTheWorkspace(t *testing.T) {
	workDir := t.TempDir()
	if _, err := testCodexProfile().Prepare(workDir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(workDir, ".codex", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	var files int
	for line := range strings.SplitSeq(string(data), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) != "config_file" {
			continue
		}
		files++
		path := strings.Trim(strings.TrimSpace(v), `"`)
		if !filepath.IsAbs(path) || !strings.HasPrefix(path, "/etc/codex/") {
			t.Errorf("config_file = %s, want a file the image ships under /etc/codex", path)
		}
		if rel, err := filepath.Rel(workDir, path); err == nil && !strings.HasPrefix(rel, "..") {
			t.Errorf("config_file = %s is under the workspace %s", path, workDir)
		}
	}
	if files == 0 {
		t.Error("config.toml names no role config_file")
	}
	if _, err := os.Stat(filepath.Join(workDir, ".codex", "agents")); !os.IsNotExist(err) {
		t.Errorf("a role directory was written under the workspace: %v", err)
	}
}

// A role file left in CODEX_HOME/agents, which the agent can write, is gone
// before Codex starts: Codex would add it as a role.
func TestWriteCodexHome_ClearsPlantedRoles(t *testing.T) {
	workDir := t.TempDir()
	planted := filepath.Join(workDir, ".codex", "agents", "nested", "helper.toml")
	if err := os.MkdirAll(filepath.Dir(planted), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planted, []byte(`name = "helper"`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := testCodexProfile().Prepare(workDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(workDir, ".codex", "agents")); !os.IsNotExist(err) {
		t.Errorf("CODEX_HOME/agents survived Prepare: %v", err)
	}
}
