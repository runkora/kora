package sessionmanager

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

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
	for line := range strings.SplitSeq(string(data), "\n") {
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
	for _, f := range []string{"guardian_approval", "guardianv2", "guardianv3", "memories"} {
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
