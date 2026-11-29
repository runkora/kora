package sessionmanager

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
)

// The token, the gateway base URL and every credential Claude Code ranks above
// the token leave the environment subprocesses inherit.
func TestTakeClaudeSubscriptionToken(t *testing.T) {
	t.Setenv(claudeOAuthTokenEnv, " sk-ant-oat01-test\n")
	for _, key := range claudeGatewayEnv {
		t.Setenv(key, "set")
	}

	if got := TakeClaudeSubscriptionToken(); got != "sk-ant-oat01-test" {
		t.Errorf("token = %q, want the trimmed token", got)
	}
	for _, key := range append([]string{claudeOAuthTokenEnv}, claudeGatewayEnv...) {
		if v, ok := os.LookupEnv(key); ok {
			t.Errorf("%s still set to %q", key, v)
		}
	}
}

// Without a token the gateway settings stay, so every run uses the gateway.
func TestTakeClaudeSubscriptionToken_NoTokenLeavesTheGateway(t *testing.T) {
	t.Setenv(claudeOAuthTokenEnv, "")
	t.Setenv("ANTHROPIC_BASE_URL", "http://gateway")
	t.Setenv("ANTHROPIC_API_KEY", "kora-managed")

	if got := TakeClaudeSubscriptionToken(); got != "" {
		t.Errorf("token = %q, want none", got)
	}
	if os.Getenv("ANTHROPIC_BASE_URL") != "http://gateway" || os.Getenv("ANTHROPIC_API_KEY") != "kora-managed" {
		t.Error("gateway settings were removed without a token")
	}
}

func TestClaudeSubscriptionModel(t *testing.T) {
	for model, want := range map[string]string{
		"gitops/sonnet": "sonnet",
		"bedrock:us/us.anthropic.claude-opus-5-5": "opus",
		"anthropic/Claude-Haiku-4.5":              "haiku",
		"openai/gpt-5":                            "",
		"":                                        "",
	} {
		if got := claudeSubscriptionModel(model); got != want {
			t.Errorf("claudeSubscriptionModel(%q) = %q, want %q", model, got, want)
		}
	}
}

// In subscription mode a Claude Code run gets the token, no gateway URL and a
// Claude Code model alias. Codex and OpenCode never get the token.
func TestProfileFor_ClaudeSubscription(t *testing.T) {
	t.Setenv("ANTHROPIC_BASE_URL", "http://gateway/")
	c := newBareController(t, ControllerConfig{WorkspacesBasePath: "/workspaces", InferenceGatewayURL: "http://gateway", ClaudeOAuthToken: "sk-ant-oat01-test"})

	req := CreateSessionRequest{RunID: "run-1", TenantID: "tenant-1", AgentTypeID: "agent-1", Model: "gitops/sonnet", Framework: "claude-code"}
	profile, _, url, ok := c.profileFor(context.Background(), req, "tok")
	if !ok {
		t.Fatal("claude-code got no profile")
	}
	if url != "" {
		t.Errorf("inference URL = %q, want none", url)
	}
	p := profile.(*claudeProfile)
	if p.cfg.Model != "sonnet" {
		t.Errorf("model = %q, want sonnet", p.cfg.Model)
	}
	if !slices.Contains(p.cfg.ExtraEnv, claudeOAuthTokenEnv+"=sk-ant-oat01-test") {
		t.Errorf("env lacks the token: %v", p.cfg.ExtraEnv)
	}
	for _, e := range p.cfg.ExtraEnv {
		if strings.HasPrefix(e, "ANTHROPIC_BASE_URL=") {
			t.Errorf("env points Claude Code at the gateway: %q", e)
		}
	}

	for _, framework := range []string{"codex", "opencode"} {
		req.Framework = framework
		profile, _, _, _ := c.profileFor(context.Background(), req, "tok")
		env, err := profile.Prepare(t.TempDir())
		if err != nil {
			t.Fatalf("%s: prepare: %v", framework, err)
		}
		for _, e := range env {
			if strings.HasPrefix(e, claudeOAuthTokenEnv+"=") {
				t.Errorf("%s got the subscription token", framework)
			}
		}
	}
}
