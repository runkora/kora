package sessionmanager

import (
	"os"
	"regexp"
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
	} {
		if !regexp.MustCompile(want).Match(data) {
			t.Errorf("Dockerfile.session-manager lacks %s", want)
		}
	}
	req, err := os.ReadFile("../../../cmd/session-manager/agent-clis/codex-requirements.toml")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`(?m)^model_catalog_json = "/etc/codex/models\.json"$`, `(?m)^\[features\]\nunified_exec = false$`} {
		if !regexp.MustCompile(want).Match(req) {
			t.Errorf("codex-requirements.toml lacks %s:\n%s", want, req)
		}
	}
}

// The agent CLIs' postinstall scripts pick a binary from the build host's CPU,
// so the image installs without them and copies the musl platform binaries.
func TestSessionManagerImageSkipsAgentCLIInstallScripts(t *testing.T) {
	data, err := os.ReadFile("../../../Dockerfile.session-manager")
	if err != nil {
		t.Fatalf("read Dockerfile.session-manager: %v", err)
	}
	for _, want := range []string{
		`npm ci --omit=dev --ignore-scripts`,
		`cp "node_modules/@anthropic-ai/claude-code-linux-\$\{arch\}-musl/claude" /out/claude`,
		`cp "node_modules/@opencode/cli-linux-\$\{arch\}-musl/bin/opencode" /out/opencode`,
	} {
		if !regexp.MustCompile(want).Match(data) {
			t.Errorf("Dockerfile.session-manager lacks %s", want)
		}
	}
}
