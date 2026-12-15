package sessionmanager

import (
	"os"
	"path/filepath"
	"regexp"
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

// codexConfigKeys returns the config's key = value lines by table ("" is the
// top level), values as written.
func codexConfigKeys(t *testing.T, workDir string) map[string]map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(workDir, ".codex", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]string{"": {}}
	table := ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			table = strings.Trim(line, "[]")
			if out[table] == nil {
				out[table] = map[string]string{}
			}
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			out[table][strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

// No Codex feature may send a request for a model other than the run's: the
// grant holds one. Model-valued keys name it, and the features that hard-code
// their own model are off.
func TestWriteCodexHome_OnlyTheRunModel(t *testing.T) {
	p := testCodexProfile()
	workDir := t.TempDir()
	if _, err := p.Prepare(workDir); err != nil {
		t.Fatal(err)
	}
	cfg := codexConfigKeys(t, workDir)
	want := `"openai/gpt-5-5"`
	for table, key := range map[string]string{"": "review_model", "agents": "default_subagent_model", "memories": "extract_model"} {
		if got := cfg[table][key]; got != want {
			t.Errorf("[%s] %s = %q, want %s", table, key, got, want)
		}
	}
	if got := cfg["memories"]["consolidation_model"]; got != want {
		t.Errorf("memories.consolidation_model = %q, want %s", got, want)
	}
	if got := cfg[""]["approvals_reviewer"]; got != `"user"` {
		t.Errorf("approvals_reviewer = %q, want \"user\"", got)
	}
	for _, f := range []string{"guardian_approval", "guardian_ext", "guardianv2", "guardianv3", "memories", "memory_tool", "realtime_conversation"} {
		if got := cfg["features"][f]; got != "false" {
			t.Errorf("[features] %s = %q, want false", f, got)
		}
	}
	// The only model slugs in the file are the run's.
	slug := regexp.MustCompile(`"[^"\s]*gpt-[^"\s]*"`)
	for table, keys := range cfg {
		for k, v := range keys {
			if k == "developer_instructions" {
				continue
			}
			if slug.MatchString(v) && v != want {
				t.Errorf("[%s] %s = %s names a model other than %s", table, k, v, want)
			}
		}
	}
}

// With no model set, no model-valued key is written.
func TestWriteCodexHome_NoModelNoModelKeys(t *testing.T) {
	p := testCodexProfile()
	p.cfg.Model = ""
	workDir := t.TempDir()
	if _, err := p.Prepare(workDir); err != nil {
		t.Fatal(err)
	}
	cfg := codexConfigKeys(t, workDir)
	for table, key := range map[string]string{"": "review_model", "agents": "default_subagent_model", "memories": "extract_model"} {
		if v, ok := cfg[table][key]; ok {
			t.Errorf("[%s] %s = %s written without a model", table, key, v)
		}
	}
	if _, ok := cfg["memories"]["consolidation_model"]; ok {
		t.Error("memories.consolidation_model written without a model")
	}
	if _, ok := cfg["agents"]; ok {
		t.Error("[agents] written without a model")
	}
}
