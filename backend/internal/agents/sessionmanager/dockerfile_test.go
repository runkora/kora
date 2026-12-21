package sessionmanager

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// OpenCode's grep, glob and list tools need ripgrep and download it from GitHub
// when none is on PATH. The agent pod cannot reach GitHub, so the image must ship it.
func TestSessionManagerImageShipsRipgrep(t *testing.T) {
	data, err := os.ReadFile("../../../Dockerfile.session-manager")
	if err != nil {
		t.Fatalf("read Dockerfile.session-manager: %v", err)
	}
	if !regexp.MustCompile(`(?m)^RUN apk add [^\n]*\bripgrep\b`).Match(data) {
		t.Error("Dockerfile.session-manager runtime stage must apk add ripgrep so OpenCode does not download rg")
	}
}

// The container runs ./kora, and harness children orphaned when a harness is killed reparent to
// PID 1. Only an init reaps them, so the image must run kora under tini or zombies pile up.
func TestSessionManagerImageRunsUnderTini(t *testing.T) {
	data, err := os.ReadFile("../../../Dockerfile.session-manager")
	if err != nil {
		t.Fatalf("read Dockerfile.session-manager: %v", err)
	}
	if !regexp.MustCompile(`(?m)^RUN apk add [^\n]*\btini\b`).Match(data) {
		t.Error("Dockerfile.session-manager runtime stage must apk add tini")
	}
	if !regexp.MustCompile(`(?m)^ENTRYPOINT \["/sbin/tini", "--"\]$`).Match(data) {
		t.Error(`Dockerfile.session-manager must set ENTRYPOINT ["/sbin/tini", "--"] (without -g, so signals reach only ./kora)`)
	}
	if !regexp.MustCompile(`(?m)^CMD \["\./kora"\]$`).Match(data) {
		t.Error(`Dockerfile.session-manager must keep CMD ["./kora"]`)
	}
}

// Codex reads its managed requirements from /etc/codex/requirements.toml: the
// only place that can turn unified exec off, and the catalog they name.
func TestSessionManagerImageShipsCodexConfig(t *testing.T) {
	data, err := os.ReadFile("../../../Dockerfile.session-manager")
	if err != nil {
		t.Fatalf("read Dockerfile.session-manager: %v", err)
	}
	for _, want := range []string{
		`(?m)^COPY cmd/session-manager/agent-clis/codex-requirements\.toml /etc/codex/requirements\.toml$`,
		`(?m)^COPY --from=codex /out/models\.json /etc/codex/models\.json$`,
		`(?m)^COPY cmd/session-manager/agent-clis/codex-subagent-role\.toml /etc/codex/subagent-role\.toml$`,
	} {
		if !regexp.MustCompile(want).Match(data) {
			t.Errorf("Dockerfile.session-manager lacks %s", want)
		}
	}
	req, err := os.ReadFile("../../../cmd/session-manager/agent-clis/codex-requirements.toml")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`(?m)^model_catalog_json = "/etc/codex/models\.json"$`, `(?m)^\[features\]\nunified_exec = false$`,
		`(?m)^guardian_approval = false$`, `(?m)^guardianv2 = false$`, `(?m)^guardianv3 = false$`} {
		if !regexp.MustCompile(want).Match(req) {
			t.Errorf("codex-requirements.toml lacks %s:\n%s", want, req)
		}
	}
}

// The subagent role file the image ships carries the sandbox instructions the
// root's config carries, and nothing else Codex would apply to a subagent.
func TestCodexSubagentRoleFileMatchesTheSandboxInstructions(t *testing.T) {
	data, err := os.ReadFile("../../../cmd/session-manager/agent-clis/codex-subagent-role.toml")
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for line := range strings.SplitSeq(string(data), "\n") {
		if line = strings.TrimSpace(line); line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		keys = append(keys, line)
	}
	want := `developer_instructions = "` + sandboxToolInstructions + `"`
	if len(keys) != 1 || keys[0] != want {
		t.Errorf("codex-subagent-role.toml = %q, want only %s", keys, want)
	}
	if codexSubagentRoleFile != "/etc/codex/subagent-role.toml" {
		t.Errorf("codexSubagentRoleFile = %s, not the path the image copies the file to", codexSubagentRoleFile)
	}
}
